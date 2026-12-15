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

package database

import (
	"context"
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	frontierV1 "github.com/NationalLibraryOfNorway/veidemann/api/frontier/v1"
	"github.com/redis/go-redis/v9"
	r "gopkg.in/rethinkdb/rethinkdb-go.v6"
)

//go:embed lua/chg_delayed_queue.lua
var redisChgDelayedQueueScript string

// Database is an abstraction layer between the business layer and database implementation details
type Database interface {
	UpdateJobExecutions(ctx context.Context) (int, error)
	RemoveFromUriQueue(ctx context.Context) (int, error)
	MoveWaitToReady(ctx context.Context) (int, error)
	MoveBusyToTimeout(ctx context.Context) (int, error)
	MoveRunningToTimeout(ctx context.Context) (int, error)
	TimeoutCrawlExecutions(ctx context.Context) (int, error)
}

// rethinkdb constants
const (
	rethinkDbTableUriQueue        = "uri_queue"
	rethinkDbTableCrawlExecutions = "executions"
	rethinkDbTableJobExecutions   = "job_executions"
)

// redis constants
const (
	redisRemoveUriQueue     = "REMURI"
	redisJobExecutionPrefix = "JEID:"

	redisWaitQueue    = "chg_wait{chg}"
	redisReadyQueue   = "chg_ready{chg}"
	redisBusyQueue    = "chg_busy{chg}"
	redisTimeoutQueue = "chg_timeout{chg}"

	redisCrawlExecutionRunningQueue = "ceid_running"
	redisCrawlExecutionTimeoutQueue = "ceid_timeout"
)

type database struct {
	rethinkDB  *RethinkDbConnection
	redisClient      redis.UniversalClient
	moveScript *redis.Script
}

func NewDatabase(ctx context.Context, redisClient redis.UniversalClient, conn *RethinkDbConnection) (Database, error) {
	moveScript, err := loadRedisScript(ctx, redisClient, redisChgDelayedQueueScript)
	if err != nil {
		return nil, fmt.Errorf("failed to load lua script: %w", err)
	}

	return &database{
		redisClient:      redisClient,
		rethinkDB:  conn,
		moveScript: moveScript,
	}, nil
}

func (d *database) moveChg(ctx context.Context, fromQueue string, toQueue string) (int, error) {
	return d.moveScript.Run(ctx, d.redisClient, []string{fromQueue, toQueue}, time.Now().UTC().UnixNano()/int64(time.Millisecond)).Int()
}

func (d *database) MoveWaitToReady(ctx context.Context) (int, error) {
	return d.moveChg(ctx, redisWaitQueue, redisReadyQueue)
}

func (d *database) MoveBusyToTimeout(ctx context.Context) (int, error) {
	return d.moveChg(ctx, redisBusyQueue, redisTimeoutQueue)
}

func (d *database) MoveRunningToTimeout(ctx context.Context) (int, error) {
	return d.moveChg(ctx, redisCrawlExecutionRunningQueue, redisCrawlExecutionTimeoutQueue)
}

func (d *database) RemoveFromUriQueue(ctx context.Context) (int, error) {
	// Get up to 10000 uriIds from redis REMURI queue
	uriIds, err := d.redisClient.LRange(ctx, redisRemoveUriQueue, 0, 9999).Result()
	if err != nil {
		return 0, fmt.Errorf("failed to get list of uriIds to be removed: %w", err)
	}
	if len(uriIds) == 0 {
		return 0, nil
	}

	// Delete from rethinkdb table uri_queue
	removed, err := removeQueuedUris(ctx, d.rethinkDB, uriIds)
	if err != nil {
		return removed, fmt.Errorf("removed %d of %d queued uris: %w", removed, len(uriIds), err)
	}

	if err := deleteFromRemoveQueue(ctx, d.redisClient, uriIds); err != nil {
		return removed, fmt.Errorf("failed to remove some queued uri ids from REMURI: %w", err)
	}
	return removed, nil
}

func removeQueuedUris(ctx context.Context, rethinkDB *RethinkDbConnection, uriIds []string) (int, error) {
	term := r.Table(rethinkDbTableUriQueue).GetAll(r.Args(uriIds)).Delete(
		r.DeleteOpts{
			Durability: "soft",
		})
	wr, err := rethinkDB.execWrite(ctx, "delete-queued-uris", &term)
	return wr.Deleted, err
}

func deleteFromRemoveQueue(ctx context.Context, redis redis.UniversalClient, uriIds []string) error {
	pipe := redis.Pipeline()
	for _, uriId := range uriIds {
		pipe.LRem(ctx, redisRemoveUriQueue, 1, uriId)
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (d *database) UpdateJobExecutions(ctx context.Context) (int, error) {
	jess, err := getJobExecutionStatuses(ctx, d.redisClient)
	if err != nil {
		return 0, fmt.Errorf("failed to get job executions: %w", err)
	}
	count := 0
	for _, jes := range jess {
		replaced, err := updateJobExecution(d.rethinkDB, ctx, jes)
		if err != nil {
			return replaced, fmt.Errorf("failed to update job execution status: %w", err)
		}
		count += replaced
	}
	return count, nil
}

const jobReadBatchSize = 128

func getJobExecutionStatuses(ctx context.Context, client redis.UniversalClient) ([]map[string]interface{}, error) {
	keys, err := client.Keys(ctx, redisJobExecutionPrefix+"*").Result()
	if err != nil {
		return nil, err
	}

	statuses := make([]map[string]interface{}, 0, len(keys))
	for batch := range slices.Chunk(keys, jobReadBatchSize) {
		pipe := client.Pipeline()
		reads := make([]*redis.MapStringStringCmd, len(batch))
		for i, key := range batch {
			reads[i] = pipe.HGetAll(ctx, key)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return nil, err
		}

		for i, read := range reads {
			fields := read.Val()
			if len(fields) == 0 {
				// Frontier may have finalized the job since KEYS ran.
				continue
			}
			id := strings.TrimPrefix(batch[i], redisJobExecutionPrefix)
			statuses = append(statuses, jobExecutionStatus(id, fields))
		}
	}
	return statuses, nil
}

func jobExecutionStatus(id string, fields map[string]string) map[string]interface{} {
	status := map[string]interface{}{"id": id}
	var states []map[string]int64
	// RethinkDB compares arrays in order, so keep unchanged counts in a stable order.
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		count, err := strconv.ParseInt(fields[field], 10, 64)
		if err != nil {
			continue
		}
		if _, ok := frontierV1.CrawlExecutionStatus_State_value[field]; ok {
			states = append(states, map[string]int64{field: count})
		} else {
			status[field] = count
		}
	}
	status["executionsState"] = states
	return status
}

func updateJobExecution(rethinkDB *RethinkDbConnection, ctx context.Context, jes map[string]interface{}) (int, error) {
	term := r.Table(rethinkDbTableJobExecutions).
		Get(jes["id"]).
		Update(func(doc r.Term) interface{} {
			// only update if jes is active
			return r.Branch(r.Expr([]string{
				"FINISHED",
				"ABORTED_TIMEOUT",
				"ABORTED_SIZE",
				"ABORTED_MANUAL",
				"FAILED",
				"DIED",
			}).Contains(doc.Field("state")),
				nil,
				jes,
			)
		})
	wr, err := rethinkDB.execWrite(ctx, "update-job-execution-status", &term)
	return wr.Replaced, err
}

func (d *database) TimeoutCrawlExecutions(ctx context.Context) (int, error) {
	count := 0
	for {
		ceid, err := d.redisClient.LPop(ctx, redisCrawlExecutionTimeoutQueue).Result()
		if err == redis.Nil {
			break
		} else if err != nil {
			return count, fmt.Errorf("get timed out crawl execution: %w", err)
		}

		replaced, err := setCrawlExecutionStateAbortedTimeout(d.rethinkDB, ctx, ceid)
		if err != nil {
			// put ceid back in timout queue to recover
			_, rollbackErr := d.redisClient.RPush(ctx, redisCrawlExecutionTimeoutQueue, ceid).Result()
			if rollbackErr != nil {
				return count, fmt.Errorf("%w: failed to recover ceid %s (must be inserted into timeout queue manually): %v", rollbackErr, ceid, err)
			}
			break
		}
		count += replaced
	}
	return count, nil
}

func setCrawlExecutionStateAbortedTimeout(rethinkDB *RethinkDbConnection, ctx context.Context, crawlExecutionId string) (int, error) {
	term := r.Table(rethinkDbTableCrawlExecutions).Get(crawlExecutionId).Update(
		func(doc r.Term) interface{} {
			return r.Branch(
				doc.HasFields("endTime"),
				nil,
				map[string]string{
					"desiredState": frontierV1.CrawlExecutionStatus_ABORTED_TIMEOUT.String(),
				})
		})
	wr, err := rethinkDB.execWrite(ctx, "set-crawl-execution-state-aborted-timeout", &term)
	return wr.Replaced, err
}
