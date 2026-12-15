// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0

// Package oosurl validates and normalizes URLs for OOS collection.
package oosurl

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nationallibraryofnorway/whatwg-url/url"
)

// MaxLabelBytes bounds both input paths and serialized provenance values.
const MaxLabelBytes = 2048

var errInvalid = errors.New("invalid HTTP(S) URL")

// Root returns the hostname used for deduplication and the credential-free site root.
func Root(raw string) (hostname, root string, err error) {
	// WHATWG warnings don't include component offsets. Parse just the authority
	// so a warning in a discarded path cannot mask a malformed hostname.
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || (!strings.EqualFold(scheme, "https") && !strings.EqualFold(scheme, "http")) {
		return "", "", errInvalid
	}
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		raw = raw[:len(scheme)+len("://")+end]
	}
	u, err := parse(raw)
	if err != nil {
		return "", "", err
	}
	return strings.TrimSuffix(u.Hostname(), "."), u.Scheme() + "://" + u.Host() + "/", nil
}

// Provenance retains the path but never credentials, query or fragment.
func Provenance(raw string) (string, error) {
	if end := strings.IndexAny(raw, "?#"); end >= 0 {
		raw = raw[:end]
	}
	if len(raw) > MaxLabelBytes {
		return "", errInvalid
	}
	u, err := parse(raw)
	if err != nil {
		return "", err
	}
	value := u.Scheme() + "://" + u.Host() + u.Pathname()
	if len(value) > MaxLabelBytes {
		return "", errInvalid
	}
	return value, nil
}

func parse(raw string) (*url.Url, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme() != "http" && u.Scheme() != "https") {
		// Parser errors can include credentials and other sensitive input.
		return nil, errInvalid
	}
	for _, warning := range u.ValidationErrors() {
		switch warning.Code() {
		case url.CodeInvalidCredentials, url.CodeIPv6PieceLeadingZero:
			// User info is omitted from both outputs. IPv6 is serialized canonically.
			continue
		default:
			return nil, fmt.Errorf("%w (%s)", errInvalid, warning.Code())
		}
	}
	if host := strings.TrimSuffix(u.Hostname(), "."); host == "" || len(host) > 253 {
		return nil, errInvalid
	}
	return u, nil
}
