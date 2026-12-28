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

package server

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	configV1 "github.com/NationalLibraryOfNorway/veidemann/api/config/v1"
	contentwriterV1 "github.com/NationalLibraryOfNorway/veidemann/api/contentwriter/v1"
	"github.com/NationalLibraryOfNorway/veidemann/contentwriter/internal/upload"
	"github.com/NationalLibraryOfNorway/veidemann/contentwriter/internal/writer"
	"github.com/minio/minio-go/v7"
	"github.com/nationallibraryofnorway/gowarc/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_timeToNextRotation(t *testing.T) {
	ts1 := time.Date(2021, 1, 1, 0, 0, 0, 0, time.Local)
	ts2 := time.Date(2021, 11, 20, 11, 29, 59, 0, time.Local)
	ts3 := time.Date(2021, 12, 31, 23, 59, 59, 0, time.Local)
	type args struct {
		now time.Time
		p   configV1.Collection_RotationPolicy
	}
	tests := []struct {
		name   string
		args   args
		want   time.Duration
		wantOk bool
	}{
		{"none", args{ts1, configV1.Collection_NONE}, 0, false},
		{"none", args{ts2, configV1.Collection_NONE}, 0, false},
		{"none", args{ts3, configV1.Collection_NONE}, 0, false},
		{"hourly", args{ts1, configV1.Collection_HOURLY}, time.Minute * 60, true},
		{"hourly", args{ts2, configV1.Collection_HOURLY}, time.Minute*30 + time.Second*1, true},
		{"hourly", args{ts3, configV1.Collection_HOURLY}, time.Second * 1, true},
		{"daily", args{ts1, configV1.Collection_DAILY}, time.Hour * 24, true},
		{"daily", args{ts2, configV1.Collection_DAILY}, time.Hour*12 + time.Minute*30 + time.Second*1, true},
		{"daily", args{ts3, configV1.Collection_DAILY}, time.Second * 1, true},
		{"monthly", args{ts1, configV1.Collection_MONTHLY}, time.Hour * 24 * 31, true},
		{"monthly", args{ts2, configV1.Collection_MONTHLY}, time.Hour*(24*10+12) + time.Minute*30 + time.Second*1, true},
		{"monthly", args{ts3, configV1.Collection_MONTHLY}, time.Second * 1, true},
		{"yearly", args{ts1, configV1.Collection_YEARLY}, time.Hour * 24 * 365, true},
		{"yearly", args{ts2, configV1.Collection_YEARLY}, time.Hour*(24*(10+31)+12) + time.Minute*30 + time.Second*1, true},
		{"yearly", args{ts3, configV1.Collection_YEARLY}, time.Second * 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, got1 := writer.TimeToNextRotation(tt.args.now, tt.args.p)
			if got != tt.want {
				t.Errorf("timeToNextRotation() got = %v, want %v", got, tt.want)
			}
			if got1 != tt.wantOk {
				t.Errorf("timeToNextRotation() got1 = %v, want %v", got1, tt.wantOk)
			}
		})
	}
}

func Test_createFileRotationKey(t *testing.T) {
	ts1 := time.Date(2021, 1, 1, 0, 0, 0, 0, time.Local)
	ts2 := time.Date(2021, 11, 20, 11, 29, 59, 0, time.Local)
	ts3 := time.Date(2021, 12, 31, 23, 59, 59, 0, time.Local)
	type args struct {
		now time.Time
		p   configV1.Collection_RotationPolicy
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{"none", args{ts1, configV1.Collection_NONE}, ""},
		{"none", args{ts2, configV1.Collection_NONE}, ""},
		{"none", args{ts3, configV1.Collection_NONE}, ""},
		{"hourly", args{ts1, configV1.Collection_HOURLY}, "2021010100"},
		{"hourly", args{ts2, configV1.Collection_HOURLY}, "2021112011"},
		{"hourly", args{ts3, configV1.Collection_HOURLY}, "2021123123"},
		{"daily", args{ts1, configV1.Collection_DAILY}, "20210101"},
		{"daily", args{ts2, configV1.Collection_DAILY}, "20211120"},
		{"daily", args{ts3, configV1.Collection_DAILY}, "20211231"},
		{"monthly", args{ts1, configV1.Collection_MONTHLY}, "202101"},
		{"monthly", args{ts2, configV1.Collection_MONTHLY}, "202111"},
		{"monthly", args{ts3, configV1.Collection_MONTHLY}, "202112"},
		{"yearly", args{ts1, configV1.Collection_YEARLY}, "2021"},
		{"yearly", args{ts2, configV1.Collection_YEARLY}, "2021"},
		{"yearly", args{ts3, configV1.Collection_YEARLY}, "2021"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := writer.CreateFileRotationKey(tt.args.now, tt.args.p); got != tt.want {
				t.Errorf("createFileRotationKey() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_getFilename(t *testing.T) {
	ng := &gowarc.PatternNameGenerator{
		Directory: "",
		Prefix:    writer.CreateFilePrefix("foo", configV1.Collection_UNDEFINED, time.Now(), configV1.Collection_NONE),
		Serial:    0,
	}
	d1, f1 := ng.NewWarcfileName()
	d2, f2 := ng.NewWarcfileName()
	assert.Regexp(t, regexp.MustCompile(`foo-\d{14}-0001-(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|.+)\.warc`), f1)
	assert.Equal(t, "", d1)
	assert.Regexp(t, regexp.MustCompile(`foo-\d{14}-0002-(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|.+)\.warc`), f2)
	assert.Equal(t, "", d2)

	ng = &gowarc.PatternNameGenerator{
		Directory: "",
		Prefix:    writer.CreateFilePrefix("foo", configV1.Collection_UNDEFINED, time.Now(), configV1.Collection_YEARLY),
		Serial:    0,
	}
	d1, f1 = ng.NewWarcfileName()
	d2, f2 = ng.NewWarcfileName()
	assert.Regexp(t, regexp.MustCompile(`foo_\d{4}-\d{14}-0001-(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|.+)\.warc`), f1)
	assert.Equal(t, "", d1)
	assert.Regexp(t, regexp.MustCompile(`foo_\d{4}-\d{14}-0002-(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|.+)\.warc`), f2)
	assert.Equal(t, "", d2)

	ng = &gowarc.PatternNameGenerator{
		Directory: "myDir",
		Prefix:    writer.CreateFilePrefix("foo", configV1.Collection_DNS, time.Now(), configV1.Collection_MONTHLY),
		Serial:    0,
	}
	d1, f1 = ng.NewWarcfileName()
	d2, f2 = ng.NewWarcfileName()
	assert.Regexp(t, regexp.MustCompile(`foo_DNS_\d{6}-\d{14}-0001-(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|.+)\.warc`), f1)
	assert.Equal(t, "myDir", d1)
	assert.Regexp(t, regexp.MustCompile(`foo_DNS_\d{6}-\d{14}-0002-(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|.+)\.warc`), f2)
	assert.Equal(t, "myDir", d2)

	ng = &gowarc.PatternNameGenerator{
		Directory: "myDir",
		Prefix:    writer.CreateFilePrefix("foo", configV1.Collection_DNS, time.Now(), configV1.Collection_DAILY),
		Serial:    0,
	}
	d1, f1 = ng.NewWarcfileName()
	d2, f2 = ng.NewWarcfileName()
	assert.Regexp(t, regexp.MustCompile(`foo_DNS_\d{8}-\d{14}-0001-(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|.+)\.warc`), f1)
	assert.Equal(t, "myDir", d1)
	assert.Regexp(t, regexp.MustCompile(`foo_DNS_\d{8}-\d{14}-0002-(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|.+)\.warc`), f2)
	assert.Equal(t, "myDir", d2)
}

func testCollection() *configV1.ConfigObject {
	return &configV1.ConfigObject{Meta: &configV1.Meta{Name: "test"}, Spec: &configV1.ConfigObject_Collection{Collection: &configV1.Collection{}}}
}

func resource(t *testing.T, payload string) gowarc.WarcRecord {
	t.Helper()
	b := gowarc.NewRecordBuilder(gowarc.Resource, writer.RecordOptions()...)
	b.AddWarcHeader(gowarc.WarcTargetURI, "https://example.org/")
	b.AddWarcHeaderTime(gowarc.WarcDate, time.Now())
	b.AddWarcHeader(gowarc.ContentType, "text/plain")
	_, err := b.WriteString(payload)
	require.NoError(t, err)
	rec, _, err := b.Build()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, rec.Close()) })
	return rec
}

type brokenRecord struct{ gowarc.WarcRecord }
type brokenBlock struct{ gowarc.Block }

func (r brokenRecord) Block() gowarc.Block { return brokenBlock{r.WarcRecord.Block()} }
func (b brokenBlock) RawBytes() (io.Reader, error) {
	return io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(io.ErrUnexpectedEOF)), nil
}

type uploadedWARC struct {
	name string
	data []byte
}
type archiveUploads chan uploadedWARC

func (u archiveUploads) Upload(_ context.Context, path, checksum string) (minio.UploadInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return minio.UploadInfo{}, err
	}
	if checksum != fmt.Sprintf("%x", md5.Sum(data)) {
		return minio.UploadInfo{}, errors.New("incorrect upload checksum")
	}
	u <- uploadedWARC{filepath.Base(path), data}
	return minio.UploadInfo{Size: int64(len(data))}, nil
}

func TestPartialBatchQueuesUnfinishedFile(t *testing.T) {
	dir := t.TempDir()
	uploads := make(archiveUploads, 4)
	manager, err := upload.NewManager(upload.ManagerConfig{WarcDir: dir, Uploader: uploads})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- manager.Run(context.Background()) }()
	defer manager.Close()
	<-manager.StartupDone()
	opts := writer.Options{WarcDir: dir, WarcVersion: gowarc.V1_1, PoolSize: 1}
	configureUploads(&opts, manager)
	idx := captureIndex{}
	registry := newWarcWriterRegistry(opts, idx)
	defer func() { assert.NoError(t, registry.Close()) }()
	cfg := testCollection()
	meta := &contentwriterV1.WriteRequestMeta{TargetUri: "https://example.org/"}
	first := resource(t, "first")
	reply, err := registry.Write(t.Context(), cfg, meta, first, brokenRecord{resource(t, "partial body")}, resource(t, "unwritten"))
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Nil(t, reply)
	require.Empty(t, idx)

	reply, err = registry.Write(t.Context(), cfg, meta, resource(t, "fresh"))
	require.NoError(t, err)
	require.Len(t, idx, 1)
	require.NoError(t, registry.Close())
	manager.Close()
	require.NoError(t, <-done)
	require.Len(t, uploads, 2)
	failed, good := <-uploads, <-uploads
	require.True(t, strings.HasSuffix(failed.name, ".warc.open"))
	require.True(t, strings.HasSuffix(string(failed.data), "partial"))
	require.Contains(t, string(failed.data), first.RecordId())
	require.NotContains(t, string(failed.data), "unwritten")
	require.NotEqual(t, strings.TrimSuffix(failed.name, ".open"), good.name)
	require.Contains(t, reply.Meta.RecordMeta[0].StorageRef, "warcfile:"+good.name+":")
	require.Contains(t, string(good.data), "WARC-Type: warcinfo")
	require.Contains(t, string(good.data), "fresh")
}

func TestPooledRotationAndConfigChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := writer.Options{WarcDir: t.TempDir(), WarcVersion: gowarc.V1_1, PoolSize: 2}
		registry := newWarcWriterRegistry(opts, captureIndex{})
		defer func() { assert.NoError(t, registry.Close()) }()
		cfg := testCollection()
		cfg.GetCollection().CollectionDedupPolicy = configV1.Collection_HOURLY
		write := func(payload string) *contentwriterV1.WriteResponseMeta_RecordMeta {
			reply, err := registry.Write(t.Context(), cfg, &contentwriterV1.WriteRequestMeta{}, resource(t, payload))
			require.NoError(t, err)
			return reply.Meta.RecordMeta[0]
		}
		first, second := write("one"), write("two")
		require.NotEqual(t, strings.Split(first.StorageRef, ":")[1], strings.Split(second.StorageRef, ":")[1])
		time.Sleep(time.Hour)
		synctest.Wait()
		for _, m := range []*contentwriterV1.WriteResponseMeta_RecordMeta{first, second} {
			require.FileExists(t, filepath.Join(opts.WarcDir, strings.Split(m.StorageRef, ":")[1]))
		}
		third := write("three")
		require.NotEqual(t, first.CollectionFinalName, third.CollectionFinalName)
		cfg.GetCollection().Compress = true
		fourth := write("four")
		require.FileExists(t, filepath.Join(opts.WarcDir, strings.Split(third.StorageRef, ":")[1]))
		require.NoError(t, registry.Close())
		require.NoError(t, registry.Close())
		ref := strings.Split(fourth.StorageRef, ":")
		require.True(t, strings.HasSuffix(ref[1], ".warc.gz"))
		offset, err := strconv.ParseInt(ref[2], 10, 64)
		require.NoError(t, err)
		rd, err := gowarc.Open(filepath.Join(opts.WarcDir, ref[1]), gowarc.ReaderConfig{Offset: offset})
		require.NoError(t, err)
		defer func() { assert.NoError(t, rd.Close()) }()
		rec, err := rd.Next()
		require.NoError(t, err)
		defer func() { assert.NoError(t, rec.Close()) }()
		require.Equal(t, "urn:uuid:"+fourth.WarcId, rec.WarcRecord.WarcHeader().GetId(gowarc.WarcRecordID))
		_, err = registry.Write(t.Context(), cfg, &contentwriterV1.WriteRequestMeta{}, resource(t, "closed"))
		require.ErrorIs(t, err, os.ErrClosed)
	})
}

func TestRegistryFailures(t *testing.T) {
	opts := writer.Options{WarcDir: t.TempDir(), WarcVersion: gowarc.V1_1, PoolSize: 1,
		AfterFileCreationHook: func(string, int64, string) error { return io.ErrClosedPipe }}
	registry := newWarcWriterRegistry(opts, captureIndex{})
	cfg := testCollection()
	cfg.GetCollection().FileSize = -1
	meta := &contentwriterV1.WriteRequestMeta{}
	reply, err := registry.Write(t.Context(), cfg, meta, resource(t, "bad config"))
	require.Error(t, err)
	require.Nil(t, reply)
	cfg.GetCollection().FileSize = 0
	_, err = registry.Write(t.Context(), cfg, meta, resource(t, "good config"))
	require.NoError(t, err)
	require.ErrorIs(t, registry.Close(), io.ErrClosedPipe)
	require.ErrorIs(t, registry.Close(), io.ErrClosedPipe)
}

type blockingIndex struct {
	captureIndex
	started chan struct{}
	release chan struct{}
}

func (idx *blockingIndex) HasCrawledContent(ctx context.Context, collection, digest string) (*contentwriterV1.CrawledContent, error) {
	if len(idx.captureIndex) == 0 {
		close(idx.started)
		<-idx.release
	}
	return idx.captureIndex.HasCrawledContent(ctx, collection, digest)
}

func TestShutdownWaitsForConcurrentDuplicates(t *testing.T) {
	idx := &blockingIndex{captureIndex{}, make(chan struct{}), make(chan struct{})}
	registry := newWarcWriterRegistry(writer.Options{WarcDir: t.TempDir(), WarcVersion: gowarc.V1_1, PoolSize: 2}, idx)
	cfg := testCollection()
	results := make(chan contentwriterV1.RecordType, 2)
	for range 2 {
		rec := resource(t, "shared")
		slot, err := registry.acquire(cfg, configV1.Collection_UNDEFINED)
		require.NoError(t, err)
		go func() {
			defer slot.active.Done()
			reply, err := slot.writer.Write(t.Context(), &contentwriterV1.WriteRequestMeta{TargetUri: "https://example.org/"}, rec)
			if err != nil {
				t.Error(err)
				return
			}
			results <- reply.Meta.RecordMeta[0].Type
		}()
	}
	<-idx.started

	done := make(chan error, 1)
	go func() { done <- registry.Close() }()

	require.Empty(t, done)
	close(idx.release)
	require.NoError(t, <-done)
	require.Len(t, results, 2)
	require.ElementsMatch(t, []contentwriterV1.RecordType{contentwriterV1.RecordType_RESOURCE, contentwriterV1.RecordType_REVISIT}, []contentwriterV1.RecordType{<-results, <-results})
}
