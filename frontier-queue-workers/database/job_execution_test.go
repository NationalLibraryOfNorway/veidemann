/*
 * Copyright 2026 National Library of Norway.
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

package database

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/redis/go-redis/v9"
)

type jobClient struct {
	redis.UniversalClient
	keys      []string
	hashes    map[string]map[string]string
	batches   []int
	failBatch int
}

func (c *jobClient) Keys(_ context.Context, pattern string) *redis.StringSliceCmd {
	if pattern != "JEID:*" {
		return redis.NewStringSliceResult(nil, fmt.Errorf("unexpected pattern %q", pattern))
	}
	return redis.NewStringSliceResult(c.keys, nil)
}

func (c *jobClient) Pipeline() redis.Pipeliner { return &jobPipeline{client: c} }

type jobPipeline struct {
	redis.Pipeliner
	client *jobClient
	reads  int
}

func (p *jobPipeline) HGetAll(_ context.Context, key string) *redis.MapStringStringCmd {
	p.reads++
	return redis.NewMapStringStringResult(p.client.hashes[key], nil)
}

func (p *jobPipeline) Exec(ctx context.Context) ([]redis.Cmder, error) {
	c := p.client
	c.batches = append(c.batches, p.reads)
	if len(c.batches) == c.failBatch {
		return nil, context.Canceled
	}
	return nil, ctx.Err()
}

func TestJobExecutionStatuses(t *testing.T) {
	c := &jobClient{keys: []string{"JEID:first", "JEID:expired", "JEID:last"}, hashes: map[string]map[string]string{
		"JEID:first": {"SLEEPING": "4", "FETCHING": "2", "CREATED": "0", "FAILED": "bad", "bytesCrawled": "4294967296", "invalid": "bad"},
		"JEID:last":  {"documentsCrawled": "3"},
	}}
	got, err := getJobExecutionStatuses(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	want := []map[string]interface{}{
		{"id": "first", "bytesCrawled": int64(4294967296), "executionsState": []map[string]int64{{"CREATED": 0}, {"FETCHING": 2}, {"SLEEPING": 4}}},
		{"id": "last", "documentsCrawled": int64(3), "executionsState": []map[string]int64(nil)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	if !reflect.DeepEqual(c.batches, []int{3}) {
		t.Fatalf("unexpected pipeline sizes %v", c.batches)
	}
}

func TestJobExecutionStatusesDiscardPartialResultsOnError(t *testing.T) {
	c := &jobClient{hashes: map[string]map[string]string{"JEID:0": {"FETCHING": "1"}}, failBatch: 2}
	for i := 0; i <= jobReadBatchSize; i++ {
		c.keys = append(c.keys, fmt.Sprintf("JEID:%d", i))
	}
	got, err := getJobExecutionStatuses(t.Context(), c)
	if !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("got %v, %v", got, err)
	}
	if !reflect.DeepEqual(c.batches, []int{jobReadBatchSize, 1}) {
		t.Fatalf("unexpected pipeline sizes %v", c.batches)
	}
}
