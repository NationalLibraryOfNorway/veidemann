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
	"container/list"
	"context"
	"log/slog"
	"sync"
	"time"

	frontierV1 "github.com/NationalLibraryOfNorway/veidemann/api/frontier/v1"
	"github.com/NationalLibraryOfNorway/veidemann/ooshandler/internal/oosurl"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	maxPending       = 1024
	batchSize        = 64
	batchTimeout     = 2 * time.Second
	confirmationTTL  = 5 * time.Minute
	maxConfirmations = 100000
)

type outcome string

const (
	inserted   outcome = "inserted"
	duplicate  outcome = "duplicate"
	ignored    outcome = "ignored"
	overloaded outcome = "overloaded"
	failed     outcome = "failed"
	canceled   outcome = "canceled"
)

type seedStore interface {
	save(context.Context, []discovery) []seedResult
}

type seedResult struct {
	duplicate bool
	err       error
}

type pendingSeed struct {
	queued    time.Time
	discovery discovery
	done      chan struct{}
	result    seedResult
}

type confirmation struct {
	hostname string
	expires  time.Time
}

type Handler struct {
	store    seedStore
	interval time.Duration
	queue    chan *pendingSeed
	stopped  chan struct{}

	mu            sync.Mutex
	draining      bool
	waiting       int
	pending       map[string]*pendingSeed
	confirmed     map[string]time.Time
	confirmations list.List
}

func NewHandler(store seedStore, batchInterval time.Duration) *Handler {
	return &Handler{
		store:     store,
		interval:  batchInterval,
		queue:     make(chan *pendingSeed, maxPending),
		stopped:   make(chan struct{}),
		pending:   make(map[string]*pendingSeed),
		confirmed: make(map[string]time.Time),
	}
}

func (h *Handler) handle(ctx context.Context, uri *frontierV1.QueuedUri) (outcome, error) {
	if err := ctx.Err(); err != nil {
		return canceled, status.FromContextError(err).Err()
	}
	hostname, root, err := oosurl.Root(uri.GetUri())
	if err != nil {
		return ignored, nil
	}

	h.mu.Lock()
	select {
	case <-h.stopped:
		h.mu.Unlock()
		return failed, status.Error(codes.Unavailable, "OOS handler stopped")
	default:
	}
	if h.draining {
		h.mu.Unlock()
		return failed, status.Error(codes.Unavailable, "OOS handler draining")
	}
	if time.Now().Before(h.confirmed[hostname]) {
		h.mu.Unlock()
		oosEvents.WithLabelValues("cache_hit").Inc()
		return duplicate, nil
	}
	pending, shared := h.pending[hostname]
	if h.waiting == maxPending || (!shared && len(h.pending) == maxPending) {
		h.mu.Unlock()
		return overloaded, status.Error(codes.ResourceExhausted, "OOS queue is full")
	}
	if shared {
		oosEvents.WithLabelValues("coalesced").Inc()
	} else {
		pending = &pendingSeed{
			queued:    time.Now(),
			discovery: discovery{hostname: hostname, root: root, labels: discoveryLabels(uri)},
			done:      make(chan struct{}),
		}
		h.pending[hostname] = pending
		oosQueueDepth.Inc()
		h.queue <- pending
	}
	h.waiting++
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		h.waiting--
		h.mu.Unlock()
	}()
	select {
	case <-pending.done:
		if pending.result.err != nil {
			return failed, status.Error(codes.Unavailable, "OOS seed persistence failed")
		}
		if shared || pending.result.duplicate {
			return duplicate, nil
		}
		return inserted, nil
	case <-ctx.Done():
		return canceled, status.FromContextError(ctx.Err()).Err()
	case <-h.stopped:
		return failed, status.Error(codes.Unavailable, "OOS handler stopped")
	}
}

// Drain stops admission while the worker finishes already accepted discoveries.
func (h *Handler) Drain() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.draining {
		h.draining = true
		close(h.queue)
	}
}

func (h *Handler) Run(ctx context.Context) {
	defer func() {
		h.mu.Lock()
		close(h.stopped)
		if n := len(h.pending); n > 0 {
			oosEvents.WithLabelValues("shutdown_discard").Add(float64(n))
			slog.Warn("Discarding pending discoveries", "count", n)
		}
		oosQueueDepth.Sub(float64(len(h.queue)))
		h.mu.Unlock()
	}()

	timer := time.NewTimer(h.interval)
	timer.Stop()
	defer timer.Stop()
	batch := make([]*pendingSeed, 0, batchSize)
	seeds := make([]discovery, 0, batchSize)
	for ctx.Err() == nil {
		select {
		case first, ok := <-h.queue:
			if !ok {
				return
			}
			oosQueueDepth.Dec()
			batch = append(batch, first)
		case <-ctx.Done():
			return
		}

		// Allow nearby submissions to share a query and space out batch starts.
		timer.Reset(h.interval)
		select {
		case <-timer.C:
		case <-ctx.Done():
			return
		}
	drain:
		for len(batch) < batchSize {
			select {
			case pending, ok := <-h.queue:
				if !ok {
					break drain
				}
				oosQueueDepth.Dec()
				batch = append(batch, pending)
			default:
				break drain
			}
		}
		oosBatchSize.Observe(float64(len(batch)))
		for _, pending := range batch {
			oosWait.Observe(time.Since(pending.queued).Seconds())
			seeds = append(seeds, pending.discovery)
		}
		started := time.Now()
		batchCtx, cancel := context.WithTimeout(ctx, batchTimeout)
		results := h.store.save(batchCtx, seeds)
		cancel()
		oosDatabaseBatchDuration.Observe(time.Since(started).Seconds())
		h.complete(batch, results)
		clear(batch)
		clear(seeds)
		batch = batch[:0]
		seeds = seeds[:0]
	}
}

func (h *Handler) complete(batch []*pendingSeed, results []seedResult) {
	now := time.Now()
	var failures int
	var firstError error
	h.mu.Lock()
	for i, pending := range batch {
		result := results[i]
		pending.result = result
		delete(h.pending, pending.discovery.hostname)
		if result.err == nil {
			h.remember(pending.discovery.hostname, now)
		} else {
			failures++
			if firstError == nil {
				firstError = result.err
			}
		}
		close(pending.done)
	}
	h.mu.Unlock()
	if failures > 0 {
		slog.Warn("Could not confirm OOS seeds", "failed", failures, "batch_size", len(batch), "error", firstError)
	}
}

// Called with mu held. Confirmations expire in insertion order.
func (h *Handler) remember(hostname string, now time.Time) {
	for oldest := h.confirmations.Front(); oldest != nil; oldest = h.confirmations.Front() {
		entry := oldest.Value.(confirmation)
		if len(h.confirmed) < maxConfirmations && now.Before(entry.expires) {
			break
		}
		delete(h.confirmed, entry.hostname)
		h.confirmations.Remove(oldest)
	}
	expires := now.Add(confirmationTTL)
	h.confirmed[hostname] = expires
	h.confirmations.PushBack(confirmation{hostname: hostname, expires: expires})
}
