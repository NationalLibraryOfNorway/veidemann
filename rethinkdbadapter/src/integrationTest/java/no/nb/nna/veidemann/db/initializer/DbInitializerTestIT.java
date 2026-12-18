/*
 * Copyright 2018 National Library of Norway.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package no.nb.nna.veidemann.db.initializer;

import com.rethinkdb.net.Result;
import no.nb.nna.veidemann.api.config.v1.*;
import no.nb.nna.veidemann.db.ProtoUtils;
import no.nb.nna.veidemann.commons.db.DbException;
import no.nb.nna.veidemann.commons.db.DbService;
import no.nb.nna.veidemann.commons.db.DbUpgradeException;
import no.nb.nna.veidemann.db.AbstractRethinkDbIntegrationTest;
import no.nb.nna.veidemann.db.RethinkDbConnection;
import no.nb.nna.veidemann.db.Tables;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

import static com.rethinkdb.RethinkDB.r;
import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

public class DbInitializerTestIT extends AbstractRethinkDbIntegrationTest {
    public static RethinkDbConnection conn;

    @BeforeEach
    public void init() throws DbException {
        DbService dbService = configureDbService();
        deleteDatabaseIfPresent();
        conn = ((RethinkDbInitializer) dbService.getDbInitializer()).getDbConnection();
    }

    @AfterEach
    public void shutdown() throws DbException {
        cleanupDbService();
    }

    @Test
    public void initialize() throws DbException {
        DbService.getInstance().getDbInitializer().initialize();

        String version = conn.exec(r.table(Tables.SYSTEM.name).get("db_version").g("db_version"));
        assertThat(version).isEqualTo(CreateNewDb.DB_VERSION);

        long configObjectCount = conn.exec(r.table(Tables.CONFIG.name).count());
        assertThat(configObjectCount).isGreaterThan(0);

        List<String> executionIndexes = conn.exec(r.table(Tables.EXECUTIONS.name).indexList());
        assertThat(executionIndexes).doesNotContain("desiredState");

        Map<String, Object> o = conn.exec(r.table(Tables.CONFIG.name)
                .group("kind")
                .count()
                .ungroup()
                .map(doc -> r.array(doc.g("group").coerceTo("string"), doc.g("reduction")))
                .coerceTo("object")
        );
        assertThat(o.get("politenessConfig")).isEqualTo(1L);
        assertThat(o.get("browserScript")).isEqualTo(5L);
        assertThat(o.get("crawlJob")).isEqualTo(4L);
        assertThat(o.get("browserConfig")).isEqualTo(1L);
        assertThat(o.get("crawlConfig")).isEqualTo(1L);
        assertThat(o.get("crawlScheduleConfig")).isEqualTo(3L);
        assertThat(o.get("crawlHostGroupConfig")).isEqualTo(1L);

        try (Result<Map<String, Object>> configObjects = conn.exec(r.table(Tables.CONFIG.name))) {
            assertThat(configObjects.iterator()).toIterable()
                    .hasSize(18)
                    .allSatisfy(configObject -> {
                        assertThat(configObject.get("apiVersion")).isEqualTo("v1");
                        assertThat(configObject).containsKey("kind");
                        assertThat(configObject).containsKey((String) configObject.get("kind"));
                        assertThat(configObject).containsKey("meta");
                        assertThat(castMap(configObject.get("meta"))).containsKey("name");
                    });
        }

        try (Result<Map<String, Object>> configObjects = conn.exec(r.table(Tables.CONFIG.name)
                .filter(r.hashMap("kind", "browserConfig")))) {
            assertThat(configObjects.iterator()).toIterable()
                    .hasSize(1)
                    .allSatisfy(configObject -> {
                        assertThat(configObject.get("apiVersion")).isEqualTo("v1");
                        assertThat(configObject.get("kind")).isEqualTo("browserConfig");
                        assertThat(configObject).containsKey("browserConfig");
                        assertThat(castMap(configObject.get("browserConfig"))).containsEntry("maxInactivityTimeMs", 2000L);
                    });
        }
    }

    @SuppressWarnings("unchecked")
    private Map<String, Object> castMap(Object value) {
        return (Map<String, Object>) value;
    }

    @Test
    public void repair() throws DbException {
        DbService.getInstance().getDbInitializer().initialize();

        String version = conn.exec(r.table(Tables.SYSTEM.name).get("db_version").g("db_version"));
        assertThat(version).isEqualTo(CreateNewDb.DB_VERSION);

        List<String> tables = conn.exec(r.tableList());
        assertExpectedTables(tables);

        List<String> indexes = conn.exec(r.table(Tables.CONFIG.name).indexList());
        assertThat(indexes).containsOnly("configRefs", "kind_label_key", "label", "label_value", "lastModified", "lastModifiedBy", "name");

        conn.exec(r.tableDrop(Tables.SEEDS.name));
        conn.exec(r.table(Tables.CONFIG.name).indexDrop("configRefs"));

        tables = conn.exec(r.tableList());
        assertThat(tables).containsOnly(Tables.CONFIG.name, Tables.CRAWL_ENTITIES.name, Tables.OOS_SEEDS.name,
                Tables.EXECUTIONS.name, Tables.JOB_EXECUTIONS.name, Tables.SYSTEM.name, Tables.URI_QUEUE.name);

        indexes = conn.exec(r.table(Tables.CONFIG.name).indexList());
        assertThat(indexes).containsOnly("kind_label_key", "label", "label_value", "lastModified", "lastModifiedBy", "name");

        DbService.getInstance().getDbInitializer().initialize();

        tables = conn.exec(r.tableList());
        assertExpectedTables(tables);

        indexes = conn.exec(r.table(Tables.CONFIG.name).indexList());
        assertThat(indexes).containsOnly("configRefs", "kind_label_key", "label", "label_value", "lastModified", "lastModifiedBy", "name");
    }

    @Test
    void repairsSparseUnassignedIndexForExistingSeeds() throws DbException {
        var initializer = DbService.getInstance().getDbInitializer();
        initializer.initialize();
        var seeds = r.table(Tables.SEEDS.name);
        conn.exec(seeds.indexDrop("unassigned"));
        conn.exec(seeds.insert(r.array(
                r.hashMap("id", "missing").with("seed", r.hashMap()),
                r.hashMap("id", "null").with("seed", r.hashMap("entityRef", null)),
                r.hashMap("id", "empty").with("seed", r.hashMap("entityRef", r.hashMap("id", ""))),
                r.hashMap("id", "assigned").with("seed", r.hashMap("entityRef", r.hashMap("id", "entity"))))));

        initializer.initialize();
        initializer.initialize();
        List<String> matches = conn.exec(seeds.getAll(true).optArg("index", "unassigned")
                .g("id").coerceTo("array"));
        assertThat(matches).containsExactlyInAnyOrder("missing", "null", "empty");
        long entries = conn.exec(seeds.between(r.minval(), r.maxval()).optArg("index", "unassigned").count());
        assertThat(entries).isEqualTo(3);
    }

    @Test
    public void indexesExistingSeedHostnamesAndTracksUrlEdits() throws DbException {
        DbService.getInstance().getDbInitializer().initialize();
        var seeds = r.table(Tables.SEEDS.name);
        conn.exec(seeds.indexDrop("seedHostname"));
        conn.exec(seeds.insert(r.array(
                r.hashMap("id", "path").with("meta", r.hashMap("name", "HTTP://Example.org./path")),
                r.hashMap("id", "port").with("meta", r.hashMap("name", "https://example.org:8080?q=x")),
                r.hashMap("id", "auth").with("meta", r.hashMap("name", "https://user:secret@example.org/p")),
                r.hashMap("id", "subdomain").with("meta", r.hashMap("name", "https://www.example.org/")),
                r.hashMap("id", "idna").with("meta", r.hashMap("name", "https://xn--bcher-kva.example/")),
                r.hashMap("id", "ipv6").with("meta", r.hashMap("name", "http://[2001:db8::1]:8080/path")),
                r.hashMap("id", "unsupported").with("meta", r.hashMap("name", "ftp://example.org/path")),
                r.hashMap("id", "invalid").with("meta", r.hashMap("name", "https://example.org:bad/path")),
                r.hashMap("id", "missing"))));

        DbService.getInstance().getDbInitializer().initialize();

        List<String> matches = conn.exec(seeds.getAll("example.org").optArg("index", "seedHostname")
                .g("id").coerceTo("array"));
        assertThat(matches).containsExactlyInAnyOrder("path", "port", "auth");
        matches = conn.exec(seeds.getAll("www.example.org", "xn--bcher-kva.example", "[2001:db8::1]")
                .optArg("index", "seedHostname").g("id").coerceTo("array"));
        assertThat(matches).containsExactlyInAnyOrder("subdomain", "idna", "ipv6");

        conn.exec(seeds.get("path").update(r.hashMap("meta", r.hashMap("name", "https://moved.example/"))));
        matches = conn.exec(seeds.getAll("example.org").optArg("index", "seedHostname")
                .g("id").coerceTo("array"));
        assertThat(matches).containsExactlyInAnyOrder("port", "auth");
        matches = conn.exec(seeds.getAll("moved.example").optArg("index", "seedHostname")
                .g("id").coerceTo("array"));
        assertThat(matches).containsExactly("path");
    }

    @Test
    public void rejectUnsupportedVersion() throws DbException {
        DbService.getInstance().getDbInitializer().initialize();
        conn.exec(r.table(Tables.SYSTEM.name).get("db_version").update(r.hashMap("db_version", "1.13")));

        assertThatThrownBy(() -> DbService.getInstance().getDbInitializer().initialize())
                .isInstanceOf(DbUpgradeException.class)
                .hasMessageContaining("Unsupported database version '1.13'");
    }

    @Test
    public void clearsStaleCrawlExecutionDesiredStates() throws DbException {
        DbService.getInstance().getDbInitializer().initialize();

        conn.exec(r.table(Tables.EXECUTIONS.name).insert(r.array(
                r.hashMap("id", "stale")
                        .with("state", "ABORTED_TIMEOUT")
                        .with("desiredState", "ABORTED_TIMEOUT"),
                r.hashMap("id", "pending")
                        .with("state", "CREATED")
                        .with("desiredState", "ABORTED_TIMEOUT"))));
        conn.exec(r.table(Tables.SYSTEM.name)
                .get("migration_clear_stale_crawl_execution_desired_state_v1")
                .delete());

        DbService.getInstance().getDbInitializer().initialize();

        Map<String, Object> stale = conn.exec(r.table(Tables.EXECUTIONS.name).get("stale"));
        Map<String, Object> pending = conn.exec(r.table(Tables.EXECUTIONS.name).get("pending"));
        assertThat(stale).doesNotContainKey("desiredState");
        assertThat(pending).containsEntry("desiredState", "ABORTED_TIMEOUT");
    }

    private void assertExpectedTables(List<String> tables) {
        assertThat(tables).containsOnly(Tables.CONFIG.name, Tables.CRAWL_ENTITIES.name, Tables.OOS_SEEDS.name, Tables.SEEDS.name,
                Tables.EXECUTIONS.name, Tables.JOB_EXECUTIONS.name, Tables.SYSTEM.name, Tables.URI_QUEUE.name);
    }

    @Test
    void discoveriesSupportPagingAndConditionalDeletion() throws Exception {
        var service = DbService.getInstance();
        service.getDbInitializer().initialize();
        var oos = service.getOosSeedAdapter();
        var table = r.table(Tables.OOS_SEEDS.name);
        List<String> indexes = conn.exec(table.indexList());
        assertThat(indexes).containsExactly("discovered");
        var now = ProtoUtils.getNowTs();
        var seed = ConfigObject.newBuilder().setKind(Kind.seed).setApiVersion("v1")
                .setSeed(Seed.getDefaultInstance()).setId("a")
                .setMeta(Meta.newBuilder().setName("https://example.org/").setCreated(now).setCreatedBy("ooshandler"))
                .build();
        conn.exec(table.insert(ProtoUtils.protoToRethink(seed)));
        conn.exec(table.insert(ProtoUtils.protoToRethink(seed.toBuilder().setId("b"))));
        assertThat(oos.list(OosDiscovery.getDefaultInstance(), 1)).extracting(ConfigObject::getId).containsExactly("b");
        var key = OosDiscovery.newBuilder().setId("b").setCreated(now).build();
        assertThat(oos.list(key, 2)).containsExactly(seed);
        assertThat(oos.get("a")).isEqualTo(seed);
        // Two curators can independently save the same site, with different assignments.
        var config = service.getConfigAdapter();
        var entity = config.saveConfigObject(ConfigObject.newBuilder().setKind(Kind.crawlEntity).setApiVersion("v1")
                .setMeta(Meta.newBuilder().setName("Example")).setCrawlEntity(CrawlEntity.getDefaultInstance()).build());
        var ref = ConfigRef.newBuilder().setId(entity.getId()).setKind(Kind.crawlEntity).build();
        var draft = ConfigObject.newBuilder().setKind(Kind.seed).setSeed(Seed.getDefaultInstance()).setApiVersion("v1")
                .setMeta(Meta.newBuilder().setName(seed.getMeta().getName())).build();
        try (var pool = Executors.newFixedThreadPool(2)) {
            var first = pool.submit(() -> config.saveConfigObject(draft));
            var second = pool.submit(() -> config.saveConfigObject(draft.toBuilder()
                    .setSeed(Seed.newBuilder().setEntityRef(ref)).build()));
            var unassigned = first.get(10, TimeUnit.SECONDS);
            var assigned = second.get(10, TimeUnit.SECONDS);
            assertThat(unassigned.getId()).isNotBlank().isNotEqualTo(assigned.getId());
            assertThat(assigned.getId()).isNotBlank();
            assertThat(unassigned.getSeed().hasEntityRef()).isFalse();
            assertThat(assigned.getSeed().getEntityRef()).isEqualTo(ref);
        }
        assertThat(oos.delete(List.of(key))).containsExactly("b");
        assertThat(oos.delete(List.of(key))).isEmpty();

        var fresh = seed.toBuilder().setId("c").setMeta(seed.getMeta().toBuilder().setName("https://fresh.com/")
                .addLabel(Label.newBuilder().setKey("execution-id").setValue("123"))).build();
        conn.exec(table.insert(ProtoUtils.protoToRethink(fresh)));
        assertThat(oos.get("c")).isEqualTo(fresh);
        assertThat(oos.get("b")).isNull();
        var preview = oos.list(OosDiscovery.getDefaultInstance(), 100, true);
        assertThat(preview).extracting(ConfigObject::getId).containsExactly("c", "a");
        assertThat(preview.getFirst().getMeta()).isEqualTo(Meta.newBuilder()
                .setName("https://fresh.com/").setCreated(now).build());
        assertThat(oos.delete(List.of(key, key.toBuilder().setId("c").build(),
                key.toBuilder().setId("a").setCreated(com.google.protobuf.Timestamp.getDefaultInstance()).build())))
                .containsExactly("c");
        assertThat(oos.get("a")).isEqualTo(seed);
        assertThat(oos.get("c")).isNull();
    }
}
