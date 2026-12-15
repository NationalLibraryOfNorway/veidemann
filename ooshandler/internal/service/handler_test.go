/*
 * Copyright 2019 National Library of Norway.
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

package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	frontierV1 "github.com/NationalLibraryOfNorway/veidemann/api/frontier/v1"
	ooshandlerV1 "github.com/NationalLibraryOfNorway/veidemann/api/ooshandler/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDiscoveryLabels(t *testing.T) {
	uri := &frontierV1.QueuedUri{
		Referrer:       "https://user:secret@REFERRER.example/article?token=sensitive#fragment",
		SeedUri:        "https://seed.example/start",
		DiscoveryPath:  "LR",
		ExecutionId:    "crawl-id",
		JobExecutionId: "job-id",
	}
	want := []label{
		{"referrer", "https://referrer.example/article"},
		{"seed", "https://seed.example/start"},
		{"discovery-path", "LR"},
		{"execution-id", "crawl-id"},
		{"job-execution-id", "job-id"},
	}
	if got := discoveryLabels(uri); !reflect.DeepEqual(got, want) {
		t.Errorf("labels = %#v, want %#v", got, want)
	}
	if got := discoveryLabels(&frontierV1.QueuedUri{
		Referrer: "mailto:example@example.org",
		SeedUri:  "https://seed.example/" + strings.Repeat("a", maxLabelBytes),
	}); len(got) != 0 {
		t.Errorf("invalid and oversized labels = %#v", got)
	}
}

type storeFunc func(context.Context, []discovery) []seedResult

func (f storeFunc) save(ctx context.Context, seeds []discovery) []seedResult {
	return f(ctx, seeds)
}

func TestHandlerBatchesHostnamesAndCachesConfirmedResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		batches := make(chan []discovery, 2)
		h := NewHandler(storeFunc(func(_ context.Context, seeds []discovery) []seedResult {
			batches <- append([]discovery(nil), seeds...)
			return make([]seedResult, len(seeds))
		}), 200*time.Millisecond)
		go h.Run(ctx)

		first := submit(t, ctx, h, "http://example.org/start", "https://first.example/from")
		synctest.Wait()
		sameHost := submit(t, ctx, h, "https://example.org:8080/other", "https://second.example/from")
		subdomain := submit(t, ctx, h, "https://www.example.org/", "")
		synctest.Wait()

		batch := <-batches
		if len(batch) != 2 || batch[0].root != "http://example.org/" || batch[1].hostname != "www.example.org" {
			t.Fatalf("unexpected batch: %#v", batch)
		}
		if want := []label{{"referrer", "https://first.example/from"}}; !reflect.DeepEqual(batch[0].labels, want) {
			t.Errorf("first discovery labels = %#v, want %#v", batch[0].labels, want)
		}
		if got := []outcome{<-first, <-sameHost, <-subdomain}; !reflect.DeepEqual(got, []outcome{inserted, duplicate, inserted}) {
			t.Errorf("unexpected outcomes: %v", got)
		}

		result, err := h.handle(ctx, &frontierV1.QueuedUri{Uri: "https://example.org/another"})
		if result != duplicate || err != nil || len(batches) != 0 {
			t.Fatalf("cached lookup returned %q, %v and queued %d batches", result, err, len(batches))
		}
		time.Sleep(confirmationTTL)
		<-submit(t, ctx, h, "https://example.org/again", "")
		if batch := <-batches; len(batch) != 1 || batch[0].hostname != "example.org" {
			t.Errorf("unexpected batch after cache expiration: %#v", batch)
		}
	})
}

func submit(t *testing.T, ctx context.Context, h *Handler, uri, referrer string) <-chan outcome {
	t.Helper()
	result := make(chan outcome, 1)
	go func() {
		outcome, err := h.handle(ctx, &frontierV1.QueuedUri{Uri: uri, Referrer: referrer})
		if err != nil {
			t.Errorf("handle %q: %v", uri, err)
		}
		result <- outcome
	}()
	return result
}

func TestHandlerLimitsBatchSizeAndRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		const interval = 200 * time.Millisecond
		type observedBatch struct {
			start time.Time
			size  int
		}
		batches := make(chan observedBatch, 2)
		h := NewHandler(storeFunc(func(_ context.Context, seeds []discovery) []seedResult {
			batches <- observedBatch{start: time.Now(), size: len(seeds)}
			return make([]seedResult, len(seeds))
		}), interval)
		go h.Run(ctx)

		requests := make([]<-chan outcome, batchSize+1)
		for i := range requests {
			requests[i] = submit(t, ctx, h, fmt.Sprintf("https://www%d.example.org", i), "")
		}
		first, second := <-batches, <-batches
		if first.size != batchSize || second.size != 1 || second.start.Sub(first.start) < interval {
			t.Errorf("batches had sizes %d and %d, %v apart", first.size, second.size, second.start.Sub(first.start))
		}
		for _, result := range requests {
			if got := <-result; got != inserted {
				t.Errorf("submission outcome = %q, want %q", got, inserted)
			}
		}
	})
}

func TestHandlerBoundsWaitingSubmissions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h := NewHandler(storeFunc(func(context.Context, []discovery) []seedResult {
			t.Error("the worker saved a batch before its interval")
			return nil
		}), time.Second)
		go h.Run(ctx)
		uri := &frontierV1.QueuedUri{Uri: "https://same.example/"}
		for range maxPending {
			go func() {
				_, _ = h.handle(ctx, uri)
			}()
		}
		synctest.Wait()
		got, err := h.handle(ctx, uri)
		if got != overloaded || status.Code(err) != codes.ResourceExhausted {
			t.Errorf("full queue returned %q, %v", got, err)
		}
	})
}

func TestSubmitUriDoesNotCacheDatabaseFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		calls := 0
		h := NewHandler(storeFunc(func(_ context.Context, batch []discovery) []seedResult {
			calls++
			if calls == 1 {
				return []seedResult{{err: errors.New("database unavailable")}}
			}
			return make([]seedResult, len(batch))
		}), time.Millisecond)
		go h.Run(ctx)
		rpc := NewOutOfScopeHandler(h)
		req := &ooshandlerV1.SubmitUriRequest{Uri: &frontierV1.QueuedUri{Uri: "http://example.org/"}}

		if _, err := rpc.SubmitUri(ctx, req); status.Code(err) != codes.Unavailable {
			t.Fatalf("SubmitUri error = %v, want Unavailable", err)
		}
		if _, err := rpc.SubmitUri(ctx, req); err != nil || calls != 2 {
			t.Errorf("second SubmitUri called store %d times with error %v", calls, err)
		}
		if _, err := rpc.SubmitUri(ctx, &ooshandlerV1.SubmitUriRequest{
			Uri: &frontierV1.QueuedUri{Uri: "tel:5550100"},
		}); err != nil || calls != 2 {
			t.Errorf("ignored SubmitUri called store %d times with error %v", calls, err)
		}
	})
}

func TestDrainFinishesQueuedBatchesAndRejectsNewArrivals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		count := 0
		h := NewHandler(storeFunc(func(ctx context.Context, seeds []discovery) []seedResult {
			count += len(seeds)
			return make([]seedResult, len(seeds))
		}), 500*time.Millisecond)
		ctx := t.Context()
		go h.Run(ctx)
		requests := make([]<-chan outcome, batchSize+1)
		for i := range requests {
			requests[i] = submit(t, ctx, h, fmt.Sprintf("https://site%d.example/", i), "")
		}
		synctest.Wait()
		h.Drain()
		h.Drain()
		if _, err := h.handle(ctx, &frontierV1.QueuedUri{Uri: "https://late.example/"}); status.Code(err) != codes.Unavailable {
			t.Fatal(err)
		}
		for _, ch := range requests {
			if got := <-ch; got != inserted {
				t.Fatal(got)
			}
		}
		<-h.stopped
		if count != len(requests) {
			t.Fatalf("saved %d of %d", count, len(requests))
		}
	})
}

func TestMalformedHostIgnoredBeforeQueueing(t *testing.T) {
	h := NewHandler(nil, time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	got, err := h.handle(ctx, &frontierV1.QueuedUri{Uri: "https://foo..org/"})
	if err != nil || got != ignored || len(h.queue) != 0 {
		t.Fatalf("malformed discovery returned %s, %v with queue length %d", got, err, len(h.queue))
	}
	if got := discoveryLabels(&frontierV1.QueuedUri{Referrer: "https://bad..example/", SeedUri: "https://valid.example/%zz"}); len(got) != 0 {
		t.Fatalf("malformed provenance retained: %v", got)
	}
}
