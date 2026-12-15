// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0
package no.nb.nna.veidemann.controller;

import com.google.common.hash.Hashing;
import com.google.protobuf.util.Timestamps;
import io.grpc.Status;
import io.grpc.StatusRuntimeException;
import io.grpc.stub.StreamObserver;
import no.nb.nna.veidemann.api.config.v1.*;
import no.nb.nna.veidemann.commons.auth.AllowedRoles;
import no.nb.nna.veidemann.commons.db.DbException;
import no.nb.nna.veidemann.commons.db.OosSeedAdapter;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.util.HashSet;
import java.util.Locale;
import java.util.concurrent.Callable;

final class OosSeedsService extends OosSeedsGrpc.OosSeedsImplBase {
    private static final Logger LOG = LoggerFactory.getLogger(OosSeedsService.class);
    private final OosSeedAdapter discoveries;
    private final ScopeServiceClient scope;

    OosSeedsService(OosSeedAdapter discoveries, ScopeServiceClient scope) {
        this.discoveries = discoveries;
        this.scope = scope;
    }

    private static <T> void reply(StreamObserver<T> out, Callable<T> action) {
        try {
            out.onNext(action.call());
            out.onCompleted();
        } catch (IllegalArgumentException e) {
            out.onError(Status.INVALID_ARGUMENT.withDescription(e.getMessage()).asRuntimeException());
        } catch (StatusRuntimeException e) {
            out.onError(e);
        } catch (Exception e) {
            LOG.warn("OOS query failed", e);
            out.onError(Status.INTERNAL.withDescription("OOS query failed").asRuntimeException());
        }
    }

    @Override
    @AllowedRoles({Role.READONLY, Role.CURATOR, Role.OPERATOR, Role.ADMIN, Role.CONSULTANT})
    public void list(ListOosSeedsRequest request, StreamObserver<ListOosSeedsResponse> out) {
        reply(out, () -> {
            int size = request.getPageSize() == 0 ? 50 : request.getPageSize();
            if (size < 1 || size > 200) throw new IllegalArgumentException("Page size must be 1–200");
            if (request.hasBefore()) validate(request.getBefore());
            if (!request.getHostname().isEmpty()) {
                if (request.hasBefore() || !request.getDomainSuffix().isEmpty()) {
                    throw new IllegalArgumentException("Exact hostname lookup cannot use a cursor or suffix");
                }
                var seed = lookup(request.getHostname().strip());
                var response = ListOosSeedsResponse.newBuilder();
                if (seed != null) {
                    if (request.getKeysOnly()) {
                        seed = ConfigObject.newBuilder().setId(seed.getId()).setMeta(Meta.newBuilder()
                                .setName(seed.getMeta().getName()).setCreated(seed.getMeta().getCreated())).build();
                    }
                    response.addSeeds(seed);
                }
                return response.build();
            }
            String suffix = request.getDomainSuffix();
            if (!suffix.isEmpty() && (suffix.length() > 253 || !suffix.matches("[a-z0-9-]+(\\.[a-z0-9-]+)*"))) {
                throw new IllegalArgumentException("Expected a normalized DNS suffix");
            }
            return page(request.getBefore(), size, suffix, request.getKeysOnly());
        });
    }

    private ListOosSeedsResponse page(OosDiscovery before, int size,
                                     String suffix, boolean keysOnly) throws DbException {
        var rows = discoveries.list(before, size + 1, keysOnly);
        var page = ListOosSeedsResponse.newBuilder();
        for (var seed : rows.subList(0, Math.min(size, rows.size()))) {
            if (!suffix.isEmpty()) {
                String host = hostname(seed.getMeta().getName());
                if (!host.equals(suffix) && !host.endsWith("." + suffix)) continue;
            }
            page.addSeeds(seed);
        }
        // Advance by examined rows, even when a whole page was filtered out.
        if (rows.size() > size) {
            var last = rows.get(size - 1);
            page.setNext(OosDiscovery.newBuilder().setId(last.getId()).setCreated(last.getMeta().getCreated()));
        }
        return page.build();
    }

    private ConfigObject lookup(String input) throws DbException {
        if (input.isEmpty() || input.matches("(?s).*[/@?#\\\\\\s].*")
                || (input.contains(":") && !(input.startsWith("[") && input.endsWith("]")))) {
            throw new IllegalArgumentException("Enter a hostname without scheme, port or path");
        }
        String canonical = scope.canonicalize("https://" + input + "/");
        return discoveries.get(hash(hostname(canonical)));
    }

    static String hostname(String canonical) {
        String host = URI.create(canonical).getRawAuthority();
        if (host == null || host.contains("@")) throw new IllegalArgumentException("Invalid site root");
        int port = host.lastIndexOf(':');
        if (port > host.lastIndexOf(']')) host = host.substring(0, port);
        return host.toLowerCase(Locale.ROOT).replaceFirst("\\.$", "");
    }

    static String hash(String value) {
        return Hashing.sha256().hashString(value, StandardCharsets.UTF_8).toString();
    }

    private static void validate(OosDiscovery key) {
        if (!key.getId().matches("[0-9a-f]{64}") || !key.hasCreated() || !Timestamps.isValid(key.getCreated())
                || key.getCreated().getNanos() % 1_000_000 != 0) {
            throw new IllegalArgumentException("Invalid discovery identifier or timestamp");
        }
    }

    @Override
    @AllowedRoles({Role.CURATOR, Role.OPERATOR, Role.ADMIN})
    public void delete(DeleteOosSeedsRequest request, StreamObserver<OosResults> out) {
        reply(out, () -> {
            var keys = request.getItemsList();
            if (keys.isEmpty() || keys.size() > 100) throw new IllegalArgumentException("Select 1–100 discoveries");
            var seen = new HashSet<String>();
            for (var key : keys) {
                validate(key);
                if (!seen.add(key.getId())) throw new IllegalArgumentException("Duplicate discovery ID");
            }
            var deleted = discoveries.delete(keys);
            var results = OosResults.newBuilder();
            for (var key : keys) {
                var result = results.addResultsBuilder().setId(key.getId());
                if (!deleted.contains(key.getId())) {
                    result.setSkipped(true);
                }
            }
            return results.build();
        });
    }
}
