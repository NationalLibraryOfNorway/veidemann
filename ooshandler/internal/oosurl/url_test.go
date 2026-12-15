// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0

package oosurl

import "testing"

func TestSeedURL(t *testing.T) {
	for _, tt := range []struct {
		input, hostname, root string
	}{
		{"HTTPS://user:private@Bücher.example.:443/path?query#fragment", "xn--bcher-kva.example", "https://xn--bcher-kva.example./"},
		{"http://Website.example:8080/path", "website.example", "http://website.example:8080/"},
		{"https://www.website.example/path", "www.website.example", "https://www.website.example/"},
		{"http://127.1:80", "", ""},
		{"https://foo..example/", "", ""},
		{"https://%65xample.org/", "", ""},
		{"https://ex\tample.org/a b", "", ""},
		{"https://example.org\\@other.org/", "", ""},
		{"https:///example.org", "", ""},
		{"https:example.org", "", ""},
		{"https://0177.0.0.1/", "", ""},
		{"https://[::1]/a b?x=%zz", "[::1]", "https://[::1]/"},
		{"https://example.org/%zz", "example.org", "https://example.org/"},
		{"https://[2001:0db8::1]:8080/a", "[2001:db8::1]", "https://[2001:db8::1]:8080/"},
		{"mailto:a@example.org", "", ""},
		{"tel:5550100", "", ""},
		{"ftp://example.org/", "", ""},
		{"ws://example.org/", "", ""},
		{"https://example.org:invalid", "", ""},
		{"https://", "", ""},
		{"example.org", "", ""},
	} {
		t.Run(tt.input, func(t *testing.T) {
			hostname, root, err := Root(tt.input)
			ok := err == nil
			if hostname != tt.hostname || root != tt.root || ok != (tt.root != "") {
				t.Errorf("Root(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tt.input, hostname, root, ok, tt.hostname, tt.root, tt.root != "")
			}
		})
	}
}
