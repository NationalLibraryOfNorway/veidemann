// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0
package no.nb.nna.veidemann.db;

import no.nb.nna.veidemann.api.config.v1.ConfigObject;
import no.nb.nna.veidemann.api.config.v1.OosDiscovery;
import no.nb.nna.veidemann.commons.db.DbException;
import no.nb.nna.veidemann.commons.db.OosSeedAdapter;

import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.stream.Collectors;

import static com.rethinkdb.RethinkDB.r;

record RethinkDbOosSeedAdapter(RethinkDbConnection conn) implements OosSeedAdapter {
    @Override
    public List<ConfigObject> list(OosDiscovery before, int limit, boolean keysOnly) throws DbException {
        Object upper = before.hasCreated()
                ? r.array(ProtoUtils.tsToOdt(before.getCreated()), before.getId()) : r.maxval();
        var page = r.table(Tables.OOS_SEEDS.name)
                .between(r.minval(), upper).optArg("index", "discovered")
                .orderBy().optArg("index", r.desc("discovered")).limit(limit);
        var projection = r.hashMap("meta", r.array("name", "created"));
        List<Map<String, Object>> rows = conn.exec("oos-list",
                (keysOnly ? page.pluck("id", projection) : page).coerceTo("array"));
        return rows.stream().map(row -> ProtoUtils.rethinkToProto(row, ConfigObject.class)).toList();
    }

    @Override
    public ConfigObject get(String id) throws DbException {
        return conn.executeGet("oos-get", r.table(Tables.OOS_SEEDS.name).get(id), ConfigObject.class);
    }

    @Override
    public Set<String> delete(List<OosDiscovery> keys) throws DbException {
        if (keys.isEmpty()) return Set.of();
        var timestamps = keys.stream().collect(Collectors.toMap(OosDiscovery::getId,
                key -> ProtoUtils.tsToOdt(key.getCreated())));
        var write = r.table(Tables.OOS_SEEDS.name)
                .getAll(r.args(List.copyOf(timestamps.keySet())))
                .replace(row -> r.branch(row.g("meta").g("created")
                        .eq(r.expr(timestamps).g(row.g("id"))).default_(false), null, row))
                .optArg("return_changes", true);
        // Return only the changed keys over the wire, even for large provenance labels.
        List<String> ids = conn.exec("oos-delete", write.do_(result -> r.branch(result.g("errors").eq(0),
                result.g("changes").default_(r.array()).map(change -> change.g("old_val").g("id")),
                r.error(result.g("first_error")))));
        return Set.copyOf(ids);
    }
}
