// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"fmt"
	"os"
	"testing"
	"time"

	r "gopkg.in/rethinkdb/rethinkdb-go.v6"
)

func TestDiscoveryID(t *testing.T) {
	if discoveryID("example.org") != "bfabc37432958b063360d3ad6461c9c4735ae7f8edd46592a5e0f01452b2e4b5" {
		t.Fatal("hostname ID changed")
	}
}

func disposableStore(t testing.TB) func() *RethinkStore {
	t.Helper()
	addr := os.Getenv("OOS_TEST_DB_ADDR")
	if addr == "" {
		t.Skip("set OOS_TEST_DB_ADDR to a disposable RethinkDB")
	}
	db := fmt.Sprintf("oos_test_%d", time.Now().UnixNano())
	opts := r.ConnectOpts{Address: addr, Database: "test", Timeout: 5 * time.Second}
	setup, err := r.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = setup.Close() })
	write := func(term r.Term) {
		t.Helper()
		if _, err := term.RunWrite(setup); err != nil {
			t.Fatal(err)
		}
	}
	write(r.DBCreate(db))
	t.Cleanup(func() { write(r.DBDrop(db)) })
	for _, table := range []string{"oos_seeds", "config_seeds"} {
		write(r.DB(db).TableCreate(table))
	}
	seeds := r.DB(db).Table("config_seeds")
	oos := r.DB(db).Table("oos_seeds")
	write(seeds.IndexCreateFunc(hostnameIndex, func(row r.Term) r.Term { return row.Field("host") }))
	write(oos.IndexCreateFunc("discovered", func(row r.Term) []any { return []any{row.Field("meta").Field("created"), row.Field("id")} }))
	write(seeds.Insert(map[string]string{"host": "curated.example"}))
	opts.Database = db
	open := func() *RethinkStore {
		store, err := OpenRethinkStore(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		return store
	}
	return open
}

func TestRethinkStoreIntegration(t *testing.T) {
	open := disposableStore(t)
	a, b := open(), open()
	setup := a.session
	oos := oosTable
	batch := []discovery{{hostname: "curated.example"}, {hostname: "new.example", root: "https://new.example/", labels: []label{{"seed", "https://origin.example/"}}}}
	results := make(chan []seedResult, 2)
	for _, store := range []*RethinkStore{a, b} {
		go func() { results <- store.save(t.Context(), batch) }()
	}
	first, second := <-results, <-results
	for _, rs := range [][]seedResult{first, second} {
		if rs[0].err != nil || !rs[0].duplicate || rs[1].err != nil {
			t.Fatalf("unexpected results: %+v, %v %v", rs, rs[0].err, rs[1].err)
		}
	}
	if first[1].duplicate == second[1].duplicate {
		t.Fatal("expected one winner")
	}
	var count int
	if err := oos.Count().ReadOne(&count, setup); err != nil || count != 1 {
		t.Fatalf("count %d %v", count, err)
	}
	var doc map[string]any
	if err := oos.Get(discoveryID("new.example")).ReadOne(&doc, setup); err != nil {
		t.Fatal(err)
	}
	if doc["kind"] != "seed" || len(doc["seed"].(map[string]any)) != 0 || doc["meta"].(map[string]any)["name"] != "https://new.example/" {
		t.Fatalf("bad config: %v", doc)
	}
	if got := a.save(t.Context(), batch); !got[0].duplicate || !got[1].duplicate {
		t.Fatalf("expected existing: %+v", got)
	}
}

// BenchmarkLookupOrder isolates database lookup cost. Both orders use the
// same keys and table contents. A miss in both tables models a new site.
func BenchmarkLookupOrder(b *testing.B) {
	open := disposableStore(b)
	session := open().session
	for _, mix := range []struct {
		name                    string
		discoveries, configured int
	}{
		{"repeat", 64, 0}, {"mixed", 32, 16}, {"new", 0, 0}, {"curated", 0, 64},
	} {
		hosts := make([]string, batchSize)
		var rows, configs []map[string]any
		for i := range hosts {
			host := fmt.Sprintf("%s%d.example", mix.name, i)
			hosts[i] = host
			if i < mix.discoveries {
				rows = append(rows, discoveryRow(discoveryID(host), discovery{hostname: host, root: "https://" + host + "/"}))
			} else if i < mix.discoveries+mix.configured {
				configs = append(configs, map[string]any{"host": host})
			}
		}
		for table, docs := range map[string][]map[string]any{"oos_seeds": rows, "config_seeds": configs} {
			if len(docs) > 0 {
				if _, err := r.Table(table).Insert(docs).RunWrite(session); err != nil {
					b.Fatal(err)
				}
			}
		}
		for _, first := range []string{"oos", "config"} {
			b.Run(mix.name+"/"+first, func(b *testing.B) {
				for b.Loop() {
					remaining := hosts
					for _, primary := range []bool{first == "oos", first != "oos"} {
						if len(remaining) == 0 {
							break
						}
						var query r.Term
						keys := make([]any, len(remaining))
						for i, h := range remaining {
							if primary {
								keys[i] = discoveryID(h)
							} else {
								keys[i] = h
							}
						}
						if primary {
							query = oosTable.GetAll(keys...).Field("id")
						} else {
							query = configuredLookup(remaining)
						}
						var matches []string
						if err := query.ReadAll(&matches, session); err != nil {
							b.Fatal(err)
						}
						seen := map[string]bool{}
						for _, key := range matches {
							seen[key] = true
						}
						next := make([]string, 0, len(remaining))
						for i, key := range keys {
							if !seen[key.(string)] {
								next = append(next, remaining[i])
							}
						}
						remaining = next
					}
					if len(remaining) != batchSize-mix.discoveries-mix.configured {
						b.Fatal("incorrect lookup result")
					}
				}
			})
		}
	}
}
