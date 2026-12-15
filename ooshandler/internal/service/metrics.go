/*
 * Copyright 2018 National Library of Norway.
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
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	namespace = "veidemann"
	subsystem = "ooshandler"
)

var (
	OosRequests = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: subsystem,
		Name:      "requests_total",
		Help:      "The total number of out of scope uris handled"})

	OosDuplicate = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: subsystem,
		Name:      "requests_duplicate_total",
		Help:      "The total number of out of scope uris already handled"})

	oosOutcomes = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: subsystem,
		Name:      "request_outcomes_total",
		Help:      "OOS submissions by outcome.",
	}, []string{"outcome"})

	oosQueueDepth = promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: subsystem,
		Name:      "queue_depth",
		Help:      "Distinct OOS hostnames waiting in the database queue.",
	})

	oosDatabaseBatchDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Namespace: namespace,
		Subsystem: subsystem,
		Name:      "database_batch_duration_seconds",
		Help:      "Duration of an OOS database batch, including lookups and writes.",
	})

	oosEvents = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: subsystem,
		Name:      "events_total",
		Help:      "Cache, persistence and shutdown events.",
	}, []string{"event"})
	oosBatchSize = promauto.NewHistogram(prometheus.HistogramOpts{
		Namespace: namespace,
		Subsystem: subsystem,
		Name:      "batch_size",
		Help:      "Distinct hostnames per batch.",
		Buckets:   prometheus.ExponentialBuckets(1, 2, 7),
	})
	oosWait = promauto.NewHistogram(prometheus.HistogramOpts{
		Namespace: namespace,
		Subsystem: subsystem,
		Name:      "queue_wait_seconds",
		Help:      "Time from admission to batch execution.",
	})
	oosQueryDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Subsystem: subsystem,
		Name:      "query_duration_seconds",
		Help:      "Database time per query.",
	}, []string{"operation"})
	oosQueryRows = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: subsystem,
		Name:      "query_rows_total",
		Help:      "Hostnames submitted per operation.",
	}, []string{"operation"})
)

// Expose zero baselines so rate and increase can detect the first event
// between scrapes, including infrequent overloads and shutdown discards.
func init() {
	for _, result := range []outcome{inserted, duplicate, ignored, overloaded, failed, canceled} {
		oosOutcomes.WithLabelValues(string(result))
	}
	for _, event := range []string{"cache_hit", "coalesced", "inserted", "conflict", "shutdown_discard"} {
		oosEvents.WithLabelValues(event)
	}
	for _, operation := range []string{"discoveries", "configured", "insert"} {
		oosQueryDuration.WithLabelValues(operation)
		oosQueryRows.WithLabelValues(operation)
	}
}

func observeQuery(operation string, rows int, start time.Time) {
	oosQueryRows.WithLabelValues(operation).Add(float64(rows))
	oosQueryDuration.WithLabelValues(operation).Observe(time.Since(start).Seconds())
}
