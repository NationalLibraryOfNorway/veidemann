# Veidemann Ooshandler

Frontier submits out-of-scope URIs asynchronously. Ooshandler keeps the first
HTTP(S) site root per normalized hostname in `oos_seeds`. Each row is a v1
`ConfigObject` with kind `seed`, an empty seed specification and no entity or
job references. Curators can create ordinary seeds in `config_seeds` from discoveries
using the dashboard. Ordinary configuration queries do not include discoveries.

The primary key is the lowercase hex SHA-256 of the WHATWG hostname, including
IPv6 brackets, excluding the port and one trailing dot. The internal `oosurl` package
checks WHATWG validation errors before queueing a discovery. Credentials
are stripped and IPv6 leading zeros are normalized. Other warnings in the
scheme or authority cause the discovery to be ignored. For referrers and
source seeds the path is also validated. Invalid URL labels are omitted.

Ooshandler checks these keys in one batch, then checks the remaining hosts against the configured
`seedHostname` index. Atomic insert conflicts retain the first row. Neither
replica writes to ordinary configuration tables. A concurrent curator save can
still leave a redundant discovery. Configured seeds can share a hostname.

The native creation timestamp records discovery time. The only secondary index
is `discovered` on [meta.created, id]. Provenance labels contain the referrer,
source seed, discovery path and execution IDs when available. URL labels omit
credentials, query strings and fragments. Values over 2 KiB are omitted.
Labels are unindexed. There is no automatic expiry of stored discoveries.

## Managing discoveries

Frontier uses the asynchronous unary `OosHandler.SubmitUri` call. Ooshandler
batches the database writes. The Controller provides two unary
operations for administration through `OosSeeds`.

- `List` returns the latest discoveries or looks up one hostname. A suffix
  filter can return an empty page with a continuation cursor.
- `Delete` checks each discovery ID and creation time before removal.

The dashboard copies the URL and labels into a fresh seed and saves it via
`Config.SaveConfigObject`. RethinkDB generates the configured ID. Users with
delete permission automatically remove confirmed discoveries. Cleanup is
best effort and never retries the creation.

See [Create configured seeds from discoveries](../ctl/README.md#create-configured-seeds-from-discoveries)
for the CLI workflow using `export oos-seeds`, `jq` and `import seed`.

## Deployment

1. Build veidemannctl from the matching API revision. Build and pin matching images for rethinkdbadapter, Controller, dashboard
   and Ooshandler. Skaffold substitutes the local builds. For a release,
   replace all four image references with the published versions before
   applying manifests. The old collector image requires its PVC.
2. Run the updated initializer on the existing database. Verify both indexes
   are ready and monitor the one-time hostname index build. No configured
   seeds are moved. Keep the old collector PVC for rollback.
3. Roll out the Controller, then the matching dashboard and CLI. Older OOS
   clients use incompatible RPCs. Verify **Discovered seeds**
   loads. Roll out Ooshandler together with its new deployment and the updated
   Frontier client. The old entity selector and data directory flags are gone.
4. Verify both replicas become ready on separate hosts. On rollback restore the
   old collector image, arguments and PVC together with its original replica
   count. Leave the additive schema and discoveries intact.

Use DB_HOST, DB_PORT, DB_NAME, DB_USER and DB_PASSWORD. The Kubernetes manifest
uses the existing rethinkdb-env secret. The collector needs read access to
config_seeds and read/write access to oos_seeds. It waits for both indexes
before serving. Readiness is served on /readyz and metrics on /metrics.

## Capacity and node maintenance

Each replica has one worker and database connection, up to 1,024 pending
hosts and 1,024 waiting requests, 64 hosts per batch, a two-second database
deadline and a five-minute positive cache bounded at 100,000 entries.
DB_BATCHES_PER_SECOND (or --db-batches-per-second) defaults to 2 per replica.
Two replicas can start up to 256 host checks per second, or 384 during a
one-pod rollout surge. Actual throughput falls with database latency.

SIGTERM stops admission and allows 15 seconds for queued work within a
30-second termination grace period. Frontier continues on overload, timeout
or loss of a replica. A five-second client timeout can precede persistence.
Submissions are best effort and have no durable replay. Discovery inserts
use soft durability, so a database failure can lose recent discoveries even
after acknowledgement. Configured seeds use the ordinary Config save path.

Before production cutover, replay a representative crawl on staging with one
and two replicas. Compare Frontier throughput and tail latency with baseline,
RethinkDB CPU, write rate, disk growth, and the veidemann_ooshandler metrics
for queue depth, wait time, batch size, query duration, query rows, outcomes
and events. Drain a node hosting a replica under load and verify the other
continues persisting, the departing pod stops admission, and the replacement
becomes ready. Check shutdown_discard events and compare unique stored hosts
to the submitted set. Reduce the per-replica rate if database contention
affects Frontier. No OOS-specific retention policy is applied.

## Grafana

The [monitoring add-on](../deploy/k8s/addons/monitoring) provisions
[Veidemann Ooshandler](../deploy/k8s/base/grafana-dashboards/veidemann-ooshandler.json)
with the UID `ooshandler`. Select a namespace and keep **Pod** set to **All**
to compare replicas during a drain. Readiness and desired replica counts
come from kube-state-metrics and always cover the whole deployment.

Compare **Queries by operation** with **Hostnames by operation** to see
the effect of batching. The `discoveries` lookup checks `oos_seeds` first.
Only missing hosts reach the `configured` lookup. The `insert` series includes
attempts that lost a race to another writer. **New discoveries** counts
confirmed inserts, including writes completed after client cancellation.
These metrics cover Ooshandler traffic. Follow the RethinkDB link for
cluster-wide activity, including purges through the Controller.

Prometheus can miss the last scrape during shutdown. Check the departing
pod's logs for `Discarding pending discoveries` when investigating loss.

## Testing

Run against a disposable RethinkDB. The tests create and drop temporary databases.

```sh
export OOS_TEST_DB_ADDR=127.0.0.1:28015
go test -race ./...
go test -run '^$' -bench BenchmarkLookupOrder -benchtime=100x -count=3 ./internal/service
```

The benchmark compares lookup orders only, with 64-host batches containing
repeated discoveries, configured hosts, new hosts and a mixture of all three.
