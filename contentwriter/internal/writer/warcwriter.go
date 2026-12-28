/*
 * Copyright 2021 National Library of Norway.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *       http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package writer

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	configV1 "github.com/NationalLibraryOfNorway/veidemann/api/config/v1"
	contentwriterV1 "github.com/NationalLibraryOfNorway/veidemann/api/contentwriter/v1"
	"github.com/NationalLibraryOfNorway/veidemann/contentwriter/database"
	"github.com/google/uuid"
	"github.com/nationallibraryofnorway/gowarc/v6"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const warcFileScheme = "warcfile"

// RecordOptions preserves contentwriter's digest and repair defaults for gowarc.
func RecordOptions(overrides ...gowarc.WarcRecordOption) []gowarc.WarcRecordOption {
	return append([]gowarc.WarcRecordOption{
		gowarc.WithDefaultDigestAlgorithm("sha1"),
		gowarc.WithDefaultDigestEncoding(gowarc.Base32),
		gowarc.WithAddMissingRecordId(true),
		gowarc.WithAddMissingContentLength(true),
		gowarc.WithAddMissingDigest(true),
		gowarc.WithFixContentLength(true),
		gowarc.WithFixDigest(true),
		gowarc.WithFixSyntaxErrors(true),
	}, overrides...)
}

type batchWriter interface {
	WriteBatch(...gowarc.WarcRecord) ([]gowarc.WriteResult, error)
	Rotate() error
	Close() error
}

type warcWriter struct {
	collection     *configV1.ConfigObject
	subCollection  configV1.Collection_SubCollectionType
	namer          *gowarc.PatternNameGenerator
	warcVersion    *gowarc.WarcVersion
	fileWriter     batchWriter
	contentAdapter database.ContentAdapter
	revisitProfile string
	now            func() time.Time

	// Keep the collection prefix stable through deduplication and the whole batch.
	lock        sync.RWMutex
	digestLocks [64]sync.Mutex
	digestSeed  maphash.Seed
	timer       *time.Timer
	closed      bool
	closeErr    error
}

type Options struct {
	WarcVersion           *gowarc.WarcVersion
	WarcDir               string
	Flush                 bool
	PoolSize              int
	Now                   func() time.Time
	FailedFileHook        func(string, error) error
	AfterFileCreationHook func(filename string, size int64, warcInfoId string) error
}

func New(
	opts Options,
	content database.ContentAdapter,
	collection *configV1.ConfigObject,
	sub configV1.Collection_SubCollectionType,
	namer *gowarc.PatternNameGenerator) (*warcWriter, error) {
	coll := collection.GetCollection()
	if coll == nil || opts.WarcVersion == nil {
		return nil, errors.New("missing collection or WARC version")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	now := opts.Now()
	namer.Directory = opts.WarcDir
	namer.Prefix = CreateFilePrefix(collection.GetMeta().GetName(), sub, now, coll.GetCollectionDedupPolicy())
	ww := &warcWriter{
		warcVersion:    opts.WarcVersion,
		contentAdapter: content,
		collection:     collection,
		subCollection:  sub,
		revisitProfile: versionToRevisitProfile(opts.WarcVersion),
		namer:          namer,
		now:            opts.Now,
		digestSeed:     maphash.MakeSeed(),
	}
	options := []gowarc.FileWriterOption{
		gowarc.WithFileNameGenerator(namer),
		gowarc.WithCompression(coll.GetCompress()),
		gowarc.WithMaxFileSize(coll.GetFileSize()),
		gowarc.WithWarcInfoFunc(ww.warcInfoGenerator),
		gowarc.WithAddWarcConcurrentToHeader(true),
		gowarc.WithFlush(opts.Flush),
		gowarc.WithFailedFileHook(func(path string, cause error) error {
			slog.Error("Retained unfinished WARC", "file", path, "error", cause)
			if opts.FailedFileHook != nil {
				return opts.FailedFileHook(path, cause)
			}
			return nil
		}),
		gowarc.WithRecordOptions(RecordOptions(gowarc.WithVersion(ww.warcVersion))...),
		gowarc.WithAfterFileCreationHook(opts.AfterFileCreationHook),
	}

	var err error
	if opts.PoolSize == 1 {
		ww.fileWriter, err = gowarc.NewFileWriter(options...)
	} else {
		ww.fileWriter, err = gowarc.NewWriterPool(opts.PoolSize, options...)
	}
	if err != nil {
		return nil, err
	}

	rotationPolicy := coll.GetFileRotationPolicy()
	dedupPolicy := coll.GetCollectionDedupPolicy()
	if dedupPolicy != configV1.Collection_NONE && (rotationPolicy == configV1.Collection_NONE || dedupPolicy < rotationPolicy) {
		rotationPolicy = dedupPolicy
	}
	if d, ok := TimeToNextRotation(now, rotationPolicy); ok {
		ww.lock.Lock()
		ww.timer = time.AfterFunc(d, func() { ww.rotate(rotationPolicy) })
		ww.lock.Unlock()
	}
	return ww, nil
}

func (ww *warcWriter) collectionName() string {
	return strings.TrimSuffix(ww.namer.Prefix, "-")
}

// Write borrows the session records. Only generated revisits belong to this writer.
func (ww *warcWriter) Write(ctx context.Context, meta *contentwriterV1.WriteRequestMeta, originals ...gowarc.WarcRecord) (*contentwriterV1.WriteReply, error) {
	ww.lock.RLock()
	defer ww.lock.RUnlock()
	if ww.closed {
		return nil, os.ErrClosed
	}
	record := slices.Clone(originals)
	revisitKeys := make([]string, len(record))
	ids := make([]uuid.UUID, len(record))
	// Serialize lookup through insertion for the same digest. Acquire the
	// stripes in order so batches with overlapping digests cannot deadlock.
	var stripes []int
	for i, r := range record {
		id, err := uuid.Parse(r.RecordId())
		if err != nil {
			return nil, fmt.Errorf("invalid WARC record ID: %w", err)
		}
		ids[i] = id
		if r.Type() != gowarc.Response && r.Type() != gowarc.Resource {
			continue
		}
		digest := r.WarcHeader().Get(gowarc.WarcPayloadDigest)
		if digest == "" {
			digest = r.WarcHeader().Get(gowarc.WarcBlockDigest)
		}
		if digest != "" {
			revisitKeys[i] = digest
			stripes = append(stripes, int(maphash.String(ww.digestSeed, digest)%uint64(len(ww.digestLocks))))
		}
	}
	slices.Sort(stripes)
	for _, i := range slices.Compact(stripes) {
		ww.digestLocks[i].Lock()
		defer ww.digestLocks[i].Unlock()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	collection := ww.collectionName()
	expires := expiresAt(ww.collection.GetCollection().GetCollectionDedupPolicy(), ww.now())
	for i, digest := range revisitKeys {
		if digest == "" {
			continue
		}
		crawledContent, err := ww.contentAdapter.HasCrawledContent(ctx, collection, digest)
		if err != nil {
			slog.Warn("Error checking for crawled content", "error", err, "collection", collection, "digest", digest)
			continue
		}
		if crawledContent == nil {
			slog.Debug("No crawled content found", "collection", collection, "digest", digest)
			continue
		}
		revisitRecord, err := ww.toRevisitRecord(record[i], crawledContent)
		if errors.Is(err, gowarc.ErrRevisitHasTrailers) {
			// Keep the full response and the existing deduplication target.
			revisitKeys[i] = ""
			continue
		}
		if err != nil {
			slog.Error("Could not create revisit record", "error", err)
			continue
		}
		defer func() {
			if err := revisitRecord.Close(); err != nil {
				slog.Warn("Could not close revisit record", "error", err, "recordId", ids[i])
			}
		}()
		record[i] = revisitRecord
		revisitKeys[i] = ""
	}

	results, err := ww.fileWriter.WriteBatch(record...)
	if err != nil {
		return nil, fmt.Errorf("wrote %d of %d records: %w", len(results), len(record), err)
	}
	if len(results) != len(record) {
		return nil, errors.New("incomplete WARC batch")
	}
	for _, res := range results {
		offset, size, ok := res.Position.PhysicalRange()
		if !ok || offset < 0 || size <= 0 || res.FileName == "" {
			return nil, errors.New("invalid WARC storage location")
		}
	}
	recordMeta := map[int32]*contentwriterV1.WriteResponseMeta_RecordMeta{}

	for i, res := range results {
		recNum := int32(i)
		rec := record[i]
		revisitKey := revisitKeys[i]

		warcId := ids[i].String()
		slog.Debug("Written record", "recordNum", recNum, "warcId", warcId, "fileName", res.FileName, "fileOffset", res.Position.Offset)

		if revisitKey != "" {
			writeErr := func() error {
				t, err := rec.Date()
				if err != nil {
					return err
				}
				cr := &contentwriterV1.CrawledContent{
					Digest:    revisitKey,
					WarcId:    warcId,
					TargetUri: meta.GetTargetUri(),
					Date:      timestamppb.New(t),
				}
				return ww.contentAdapter.WriteCrawledContent(ctx, collection, cr, expires)
			}()
			if writeErr != nil {
				slog.Error("Failed to write crawled content", "error", writeErr, "collection", collection, "digest", revisitKey)
			}
		}

		storageRef := warcFileScheme + ":" + res.FileName + ":" + strconv.FormatInt(res.Position.Offset, 10)

		recordMeta[recNum] = &contentwriterV1.WriteResponseMeta_RecordMeta{
			RecordNum:           recNum,
			Type:                fromGowarcRecordType(record[i].Type()),
			WarcId:              warcId,
			StorageRef:          storageRef,
			BlockDigest:         rec.WarcHeader().Get(gowarc.WarcBlockDigest),
			PayloadDigest:       rec.WarcHeader().Get(gowarc.WarcPayloadDigest),
			RevisitReferenceId:  rec.WarcHeader().Get(gowarc.WarcRefersTo),
			CollectionFinalName: collection,
		}
	}
	return &contentwriterV1.WriteReply{
		Meta: &contentwriterV1.WriteResponseMeta{
			RecordMeta: recordMeta,
		},
	}, nil
}

func (ww *warcWriter) toRevisitRecord(record gowarc.WarcRecord, crawledContent *contentwriterV1.CrawledContent) (gowarc.WarcRecord, error) {
	ref := &gowarc.RevisitRef{
		Profile:        ww.revisitProfile,
		TargetRecordId: "<urn:uuid:" + crawledContent.GetWarcId() + ">",
		TargetUri:      crawledContent.GetTargetUri(),
		TargetDate:     crawledContent.GetDate().AsTime().In(time.UTC).Format(time.RFC3339),
	}
	return record.ToRevisitRecord(ref)
}

func (ww *warcWriter) rotate(policy configV1.Collection_RotationPolicy) {
	ww.lock.Lock()
	defer ww.lock.Unlock()
	if ww.closed {
		return
	}
	if err := ww.fileWriter.Rotate(); err != nil {
		slog.Error("Failed rotating WARC", "error", err)
		ww.closeErr = errors.Join(ww.closeErr, err)
	}
	now := ww.now()
	ww.namer.Prefix = CreateFilePrefix(ww.collection.GetMeta().GetName(), ww.subCollection, now, ww.collection.GetCollection().GetCollectionDedupPolicy())
	if d, ok := TimeToNextRotation(now, policy); ok {
		ww.timer.Reset(d)
	}
}

func (ww *warcWriter) Close() error {
	ww.lock.Lock()
	defer ww.lock.Unlock()
	if !ww.closed {
		ww.closed = true
		if ww.timer != nil {
			ww.timer.Stop()
		}
		ww.closeErr = errors.Join(ww.closeErr, ww.fileWriter.Close())
	}
	return ww.closeErr
}

func TimeToNextRotation(now time.Time, p configV1.Collection_RotationPolicy) (time.Duration, bool) {
	var t2 time.Time

	switch p {
	case configV1.Collection_HOURLY:
		t2 = time.Date(now.Year(), now.Month(), now.Day(), now.Hour()+1, 0, 0, 0, now.Location())
	case configV1.Collection_DAILY:
		t2 = time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	case configV1.Collection_MONTHLY:
		t2 = time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, now.Location())
	case configV1.Collection_YEARLY:
		t2 = time.Date(now.Year()+1, 1, 1, 0, 0, 0, 0, now.Location())
	default:
		return 0, false
	}

	d := t2.Sub(now)
	return d, true
}

func expiresAt(p configV1.Collection_RotationPolicy, now time.Time) time.Time {
	switch p {
	case configV1.Collection_HOURLY:
		return now.Truncate(time.Hour).Add(time.Hour)

	case configV1.Collection_DAILY:
		return time.Date(
			now.Year(), now.Month(), now.Day(),
			0, 0, 0, 0, now.Location(),
		).AddDate(0, 0, 1)

	case configV1.Collection_MONTHLY:
		return time.Date(
			now.Year(), now.Month(), 1,
			0, 0, 0, 0, now.Location(),
		).AddDate(0, 1, 0)

	case configV1.Collection_YEARLY:
		return time.Date(
			now.Year(), 1, 1,
			0, 0, 0, 0, now.Location(),
		).AddDate(1, 0, 0)

	default:
		return time.Time{}
	}
}

func CreateFileRotationKey(now time.Time, p configV1.Collection_RotationPolicy) string {
	switch p {
	case configV1.Collection_HOURLY:
		return now.Format("2006010215")
	case configV1.Collection_DAILY:
		return now.Format("20060102")
	case configV1.Collection_MONTHLY:
		return now.Format("200601")
	case configV1.Collection_YEARLY:
		return now.Format("2006")
	default:
		return ""
	}
}

func CreateFilePrefix(collectionName string, subCollection configV1.Collection_SubCollectionType, ts time.Time, dedupPolicy configV1.Collection_RotationPolicy) string {
	if subCollection != configV1.Collection_UNDEFINED {
		collectionName += "_" + subCollection.String()
	}

	dedupRotationKey := CreateFileRotationKey(ts, dedupPolicy)
	if dedupRotationKey == "" {
		return collectionName + "-"
	} else {
		return collectionName + "_" + dedupRotationKey + "-"
	}
}

func versionToRevisitProfile(version *gowarc.WarcVersion) string {
	switch version {
	case gowarc.V1_1:
		return gowarc.ProfileIdenticalPayloadDigestV1_1
	case gowarc.V1_0:
		return gowarc.ProfileIdenticalPayloadDigestV1_0
	default:
		return ""
	}
}
