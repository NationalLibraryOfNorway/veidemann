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
	"errors"
	"os"
	"sync"

	configV1 "github.com/NationalLibraryOfNorway/veidemann/api/config/v1"
	contentwriterV1 "github.com/NationalLibraryOfNorway/veidemann/api/contentwriter/v1"
	"github.com/NationalLibraryOfNorway/veidemann/contentwriter/database"
	"github.com/NationalLibraryOfNorway/veidemann/contentwriter/internal/writer"
	"github.com/nationallibraryofnorway/gowarc/v6"
	"google.golang.org/protobuf/proto"
)

type WarcWriter interface {
	Write(ctx context.Context, meta *contentwriterV1.WriteRequestMeta, record ...gowarc.WarcRecord) (*contentwriterV1.WriteReply, error)
	Close() error
}

type collectionWriter struct {
	config *configV1.ConfigObject
	writer WarcWriter
	namer  gowarc.PatternNameGenerator
	active sync.WaitGroup
}

type warcWriterRegistry struct {
	writerOpts     writer.Options
	contentAdapter database.ContentAdapter
	lock           sync.Mutex
	writers        map[string]*collectionWriter
	closed         bool
	closeErr       error
}

func newWarcWriterRegistry(opts writer.Options, content database.ContentAdapter) *warcWriterRegistry {
	return &warcWriterRegistry{writerOpts: opts, contentAdapter: content, writers: make(map[string]*collectionWriter)}
}

// Admission is serialized with replacement and shutdown. Active batches release
// their slot without taking the registry lock.
func (w *warcWriterRegistry) acquire(collection *configV1.ConfigObject, sub configV1.Collection_SubCollectionType) (*collectionWriter, error) {
	w.lock.Lock()
	defer w.lock.Unlock()
	if w.closed {
		return nil, os.ErrClosed
	}
	key := collection.GetMeta().GetName() + "#" + sub.String()
	slot := w.writers[key]
	if slot == nil {
		slot = &collectionWriter{}
		w.writers[key] = slot
	}
	if slot.writer != nil && !proto.Equal(slot.config, collection) {
		slot.active.Wait()
		err := slot.writer.Close()
		slot.writer = nil
		if err != nil {
			return nil, err
		}
	}
	if slot.writer == nil {
		slot.config = proto.CloneOf(collection)
		ww, err := writer.New(w.writerOpts, w.contentAdapter, slot.config, sub, &slot.namer)
		if err != nil {
			return nil, err
		}
		slot.writer = ww
	}
	slot.active.Add(1)
	return slot, nil
}

func (w *warcWriterRegistry) Write(ctx context.Context, collection *configV1.ConfigObject, meta *contentwriterV1.WriteRequestMeta, records ...gowarc.WarcRecord) (*contentwriterV1.WriteReply, error) {
	slot, err := w.acquire(collection, meta.RecordMeta[0].GetSubCollection())
	if err != nil {
		return nil, err
	}
	defer slot.active.Done()
	return slot.writer.Write(ctx, meta, records...)
}

func (w *warcWriterRegistry) Close() error {
	w.lock.Lock()
	defer w.lock.Unlock()
	if !w.closed {
		w.closed = true
		for _, slot := range w.writers {
			slot.active.Wait()
			if slot.writer != nil {
				w.closeErr = errors.Join(w.closeErr, slot.writer.Close())
			}
		}
		clear(w.writers)
	}
	return w.closeErr
}
