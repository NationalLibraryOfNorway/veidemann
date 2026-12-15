// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0
package importutil

import "testing"

func TestOptionalEntity(t *testing.T) {
	s := SeedDesc{Uri: "https://example.org/"}
	if s.ToSeed().GetSeed().GetEntityRef() != nil {
		t.Fatal("unexpected assignment")
	}
	s.EntityId = "assigned"
	if s.ToSeed().GetSeed().GetEntityRef().GetId() != "assigned" {
		t.Fatal("lost assignment")
	}
}
