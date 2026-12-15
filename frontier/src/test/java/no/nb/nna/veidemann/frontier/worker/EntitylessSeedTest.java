// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0
package no.nb.nna.veidemann.frontier.worker;

import no.nb.nna.veidemann.api.config.v1.Annotation;
import no.nb.nna.veidemann.api.config.v1.ConfigObject;
import no.nb.nna.veidemann.api.config.v1.Kind;
import no.nb.nna.veidemann.api.config.v1.Seed;
import org.junit.jupiter.api.Test;
import java.util.Map;
import static org.assertj.core.api.Assertions.assertThat;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verifyNoInteractions;

class EntitylessSeedTest {
    @Test
    void appliesSeedOverridesWithoutEntityLookup() throws Exception {
        var frontier = mock(Frontier.class);
        var seed = ConfigObject.newBuilder().setKind(Kind.seed).setSeed(Seed.getDefaultInstance());
        var annotation = Annotation.newBuilder().setKey("script").setValue("job").build();
        var override = annotation.toBuilder().setValue("seed").build();
        seed.getMetaBuilder().addAnnotation(override);
        var resolved = new ScriptParameterResolver(frontier).GetScriptAnnotationOverridesForSeed(
                seed.build(), ConfigObject.getDefaultInstance(), Map.of("script", annotation));
        assertThat(resolved).containsEntry("script", override);
        verifyNoInteractions(frontier);
    }
}
