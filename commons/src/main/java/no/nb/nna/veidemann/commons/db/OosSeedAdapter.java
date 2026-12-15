// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0
package no.nb.nna.veidemann.commons.db;

import no.nb.nna.veidemann.api.config.v1.ConfigObject;
import no.nb.nna.veidemann.api.config.v1.OosDiscovery;
import java.util.List;
import java.util.Set;

/** Discoveries never participate in ordinary configuration queries. */
public interface OosSeedAdapter {
    default List<ConfigObject> list(OosDiscovery before, int limit) throws DbException {
        return list(before, limit, false);
    }
    List<ConfigObject> list(OosDiscovery before, int limit, boolean keysOnly) throws DbException;
    Set<String> delete(List<OosDiscovery> keys) throws DbException;
    ConfigObject get(String id) throws DbException;
}
