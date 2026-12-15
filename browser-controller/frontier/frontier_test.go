// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0

package frontier

import (
	"testing"

	"github.com/NationalLibraryOfNorway/veidemann/browser-controller/metrics"
	"github.com/prometheus/client_golang/prometheus"
)

func TestPageFetchHistogramPreservesMilliseconds(t *testing.T) {
	registry := prometheus.NewRegistry()
	registry.MustRegister(metrics.PageFetchSeconds)
	sample := func() (float64, uint64) {
		t.Helper()
		families, err := registry.Gather()
		if err != nil {
			t.Fatal(err)
		}
		h := families[0].Metric[0].GetHistogram()
		for _, bucket := range h.Bucket {
			if bucket.GetUpperBound() == 0.75 {
				return h.GetSampleSum(), bucket.GetCumulativeCount()
			}
		}
		t.Fatal("missing 750 ms bucket")
		return 0, 0
	}

	sum, count := sample()
	observePageFetch(750)
	observePageFetch(1750)
	gotSum, gotCount := sample()
	if gotSum-sum != 2.5 || gotCount-count != 1 {
		t.Fatalf("sum=%v seconds, samples at or below 750 ms=%d", gotSum-sum, gotCount-count)
	}
}
