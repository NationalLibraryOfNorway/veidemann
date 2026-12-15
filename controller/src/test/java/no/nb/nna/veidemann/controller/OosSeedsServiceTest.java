// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0
package no.nb.nna.veidemann.controller;

import com.google.protobuf.util.Timestamps;
import io.grpc.stub.StreamObserver;
import io.grpc.Context;
import io.grpc.Metadata;
import io.grpc.MethodDescriptor;
import io.grpc.ServerCall;
import io.grpc.ServerCallHandler;
import io.grpc.Status;
import no.nb.nna.veidemann.commons.auth.AuthorisationAuAuServerInterceptor;
import no.nb.nna.veidemann.commons.auth.RolesContextKey;
import java.util.EnumSet;
import no.nb.nna.veidemann.api.config.v1.*;
import no.nb.nna.veidemann.commons.db.OosSeedAdapter;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import java.util.List;
import java.util.Set;
import static org.assertj.core.api.Assertions.assertThat;
import static org.mockito.Mockito.*;

class OosSeedsServiceTest {
    private final OosSeedAdapter db = mock(OosSeedAdapter.class);
    private final ScopeServiceClient scope = mock(ScopeServiceClient.class);
    private final OosSeedsService service = new OosSeedsService(db, scope);
    private final String id = OosSeedsService.hash("example.org");
    private final OosDiscovery key = OosDiscovery.newBuilder().setId(id).setCreated(Timestamps.fromMillis(1000)).build();

    @Test
    void sharesHostnameKeysWithCollector() {
        assertThat(id).isEqualTo("bfabc37432958b063360d3ad6461c9c4735ae7f8edd46592a5e0f01452b2e4b5");
        assertThat(OosSeedsService.hostname("https://Example.org.:8080/")).isEqualTo("example.org");
        assertThat(OosSeedsService.hostname("https://[2001:db8::1]:8080/")).isEqualTo("[2001:db8::1]");
        assertThat(OosSeedsService.hostname("https://xn--bcher-kva.example./")).isEqualTo("xn--bcher-kva.example");
    }

    @Test
    void exactHostnameUsesOnePointLookupAndReturnsEmptyWhenMissing() throws Exception {
        var seed = discovery("https://example.org/").toBuilder().setId(id).build();
        when(scope.canonicalize("https://Example.ORG./")).thenReturn("https://example.org./");
        when(db.get(id)).thenReturn(seed).thenReturn(null);
        var request = ListOosSeedsRequest.newBuilder().setHostname("Example.ORG.").build();
        StreamObserver<ListOosSeedsResponse> observer = mock();
        service.list(request, observer);
        service.list(request, observer);
        var response = ArgumentCaptor.forClass(ListOosSeedsResponse.class);
        verify(observer, times(2)).onNext(response.capture());
        assertThat(response.getAllValues().getFirst().getSeedsList()).containsExactly(seed);
        assertThat(response.getValue().getSeedsList()).isEmpty();
        verify(db, times(2)).get(id);
        verifyNoMoreInteractions(db);
    }

    @Test
    void rejectsAmbiguousFilters() {
        StreamObserver<ListOosSeedsResponse> observer = mock();
        var request = ListOosSeedsRequest.newBuilder().setHostname("example.org");
        service.list(request.setBefore(key).build(), observer);
        service.list(request.clearBefore().setDomainSuffix("org").build(), observer);
        verify(observer, times(2)).onError(argThat(e -> Status.fromThrowable(e).getCode() == Status.Code.INVALID_ARGUMENT));
        verifyNoInteractions(db);
    }

    @Test
    void deletionSkipsMissingDiscoveriesInRequestOrder() throws Exception {
        var other = key.toBuilder().setId(OosSeedsService.hash("other.example")).build();
        when(db.delete(List.of(key, other))).thenReturn(Set.of(other.getId()));
        StreamObserver<OosResults> observer = mock();
        service.delete(DeleteOosSeedsRequest.newBuilder().addItems(key).addItems(other).build(), observer);
        var response = ArgumentCaptor.forClass(OosResults.class);
        verify(observer).onNext(response.capture());
        assertThat(response.getValue().getResultsList()).extracting(OosResult::getSkipped).containsExactly(true, false);
    }

    private ConfigObject discovery(String url) {
        return ConfigObject.newBuilder().setKind(Kind.seed).setApiVersion("v1")
                .setMeta(Meta.newBuilder().setName(url).setCreated(key.getCreated())
                        .addLabel(Label.newBuilder().setKey("referrer").setValue("https://example.net/path")))
                .setSeed(Seed.getDefaultInstance()).build();
    }

    @Test
    void scansOnHostnameBoundariesAndAdvancesPastEmptyPages() throws Exception {
        var excluded = discovery("http://notexample.com/").toBuilder().setId(id).build();
        var included = discovery("https://www.example.com.:8080/");
        var apex = discovery("https://example.com/");
        when(db.list(OosDiscovery.getDefaultInstance(), 101, true))
                .thenReturn(java.util.Collections.nCopies(101, excluded));
        when(db.list(key, 101, true)).thenReturn(List.of(included, apex, excluded, discovery("http://example.com.no/")));
        var request = ListOosSeedsRequest.newBuilder().setPageSize(100).setKeysOnly(true).setDomainSuffix("example.com");
        StreamObserver<ListOosSeedsResponse> observer = mock();
        service.list(request.build(), observer);
        service.list(request.setBefore(key).build(), observer);
        var response = ArgumentCaptor.forClass(ListOosSeedsResponse.class);
        verify(observer, times(2)).onNext(response.capture());
        var first = response.getAllValues().getFirst();
        assertThat(first.getSeedsList()).isEmpty();
        assertThat(first.getNext()).isEqualTo(key);
        assertThat(response.getValue().getSeedsList()).containsExactly(included, apex);
        assertThat(response.getValue().hasNext()).isFalse();
    }

    @Test
    void enforcesDiscoveryPermissionsAtTheInterceptor() {
        for (var method : OosSeedsGrpc.getServiceDescriptor().getMethods()) {
            checkPermission(method, EnumSet.noneOf(Role.class), Status.Code.UNAUTHENTICATED);
            checkPermission(method, EnumSet.of(Role.ANY_USER, Role.CURATOR), Status.Code.OK);
            boolean write = !method.getBareMethodName().equals("List");
            checkPermission(method, EnumSet.of(Role.ANY_USER, Role.READONLY),
                    write ? Status.Code.PERMISSION_DENIED : Status.Code.OK);
            checkPermission(method, EnumSet.of(Role.ANY_USER, Role.CONSULTANT),
                    write ? Status.Code.PERMISSION_DENIED : Status.Code.OK);
        }
    }

    private <T, U> void checkPermission(MethodDescriptor<T, U> method, EnumSet<Role> roles, Status.Code expected) {
        var interceptor = new AuthorisationAuAuServerInterceptor(service);
        ServerCall<T, U> call = mock();
        ServerCallHandler<T, U> next = mock();
        when(call.getMethodDescriptor()).thenReturn(method);
        var headers = new Metadata();
        Context.current().withValue(RolesContextKey.getKey(), roles)
                .run(() -> interceptor.interceptCall(call, headers, next));
        if (expected == Status.Code.OK) {
            verify(next).startCall(call, headers);
        } else {
            verifyNoInteractions(next);
            verify(call).close(argThat(s -> s.getCode() == expected), any());
        }
    }
}
