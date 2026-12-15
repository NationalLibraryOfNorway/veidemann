// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	r "gopkg.in/rethinkdb/rethinkdb-go.v6"
)

const hostnameIndex = "seedHostname"

var (
	seedsTable = r.Table("config_seeds")
	oosTable   = r.Table("oos_seeds")
)

type RethinkStore struct {
	session *r.Session
}

func OpenRethinkStore(ctx context.Context, opts r.ConnectOpts) (*RethinkStore, error) {
	session, err := r.Connect(opts)
	if err != nil {
		return nil, fmt.Errorf("connect to RethinkDB: %w", err)
	}
	// Both indexes must be available before we accept submissions.
	for _, index := range []struct {
		table r.Term
		name  string
	}{
		{seedsTable, hostnameIndex},
		{oosTable, "discovered"},
	} {
		var ready []map[string]any
		if err := index.table.IndexWait(index.name).ReadAll(&ready, session, r.RunOpts{Context: ctx}); err != nil {
			_ = session.Close()
			return nil, fmt.Errorf("wait for RethinkDB index %s: %w", index.name, err)
		}
	}
	return &RethinkStore{session: session}, nil
}

func (s *RethinkStore) Close() error {
	return s.session.Close()
}

// A stable primary key lets replicas race without replacing the first observation.
func discoveryID(host string) string {
	sum := sha256.Sum256([]byte(host))
	return hex.EncodeToString(sum[:])
}

func discoveryRow(id string, seed discovery) map[string]any {
	meta := map[string]any{
		"name":           seed.root,
		"created":        r.Now(),
		"createdBy":      "ooshandler",
		"lastModified":   r.Now(),
		"lastModifiedBy": "ooshandler",
	}
	if len(seed.labels) > 0 {
		meta["label"] = seed.labels
	}
	return map[string]any{
		"id":         id,
		"kind":       "seed",
		"apiVersion": "v1",
		"meta":       meta,
		"seed":       map[string]any{},
	}
}

// Stop after the first match even when many curated URLs share a hostname.
func configuredLookup(hosts []string) r.Term {
	return r.Expr(hosts).Filter(func(host r.Term) r.Term {
		return seedsTable.GetAllByIndex(hostnameIndex, host).Limit(1).IsEmpty().Not()
	})
}

func (s *RethinkStore) save(ctx context.Context, seeds []discovery) []seedResult {
	results := make([]seedResult, len(seeds))
	if len(seeds) == 0 {
		return results
	}
	opts := r.RunOpts{Context: ctx}
	fail := func(err error) []seedResult {
		for i := range results {
			if !results[i].duplicate {
				results[i].err = err
			}
		}
		return results
	}
	ids := make([]interface{}, len(seeds))
	for i, seed := range seeds {
		ids[i] = discoveryID(seed.hostname)
	}
	var found []string
	started := time.Now()
	err := oosTable.GetAll(ids...).Field("id").ReadAll(&found, s.session, opts)
	observeQuery("discoveries", len(ids), started)
	if err != nil {
		return fail(fmt.Errorf("lookup discoveries: %w", err))
	}
	known := make(map[string]bool, len(found))
	for _, id := range found {
		known[id] = true
	}
	hosts := make([]string, 0, len(seeds))
	for i, seed := range seeds {
		if known[ids[i].(string)] {
			results[i].duplicate = true
		} else {
			hosts = append(hosts, seed.hostname)
		}
	}
	if len(hosts) == 0 {
		return results
	}

	started = time.Now()
	var configured []string
	err = configuredLookup(hosts).ReadAll(&configured, s.session, opts)
	observeQuery("configured", len(hosts), started)
	if err != nil {
		return fail(fmt.Errorf("lookup configured seeds: %w", err))
	}
	clear(known)
	for _, host := range configured {
		known[host] = true
	}
	rows := make([]map[string]any, 0, len(hosts))
	positions := make(map[string]int, len(hosts))
	for i, seed := range seeds {
		if results[i].duplicate || known[seed.hostname] {
			results[i].duplicate = true
			continue
		}
		rows = append(rows, discoveryRow(ids[i].(string), seed))
		positions[ids[i].(string)] = i
	}
	if len(rows) == 0 {
		return results
	}
	// Project acknowledgements on the server. Rely on IDs rather than shard order.
	var changes []struct {
		ID        string `rethinkdb:"id"`
		Duplicate bool   `rethinkdb:"duplicate"`
	}
	started = time.Now()
	err = oosTable.Insert(rows, r.InsertOpts{
		Durability:    "soft",
		ReturnChanges: "always",
		Conflict:      func(_, old, _ r.Term) r.Term { return old },
	}).Field("changes").Map(func(change r.Term) interface{} {
		return map[string]any{
			"id":        change.Field("new_val").Field("id").Default(""),
			"duplicate": change.Field("old_val").Default(nil).Ne(nil),
		}
	}).ReadAll(&changes, s.session, opts)
	observeQuery("insert", len(rows), started)
	if err != nil {
		return fail(fmt.Errorf("insert discoveries: %w", err))
	}
	for _, change := range changes {
		i, ok := positions[change.ID]
		if !ok {
			continue
		}
		delete(positions, change.ID)
		results[i].duplicate = change.Duplicate
		if change.Duplicate {
			oosEvents.WithLabelValues("conflict").Inc()
		} else {
			oosEvents.WithLabelValues("inserted").Inc()
		}
	}
	for _, i := range positions {
		results[i].err = fmt.Errorf("unconfirmed discovery write")
	}
	return results
}
