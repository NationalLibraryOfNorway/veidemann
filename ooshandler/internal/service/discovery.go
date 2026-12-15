// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0

package service

import (
	frontierV1 "github.com/NationalLibraryOfNorway/veidemann/api/frontier/v1"
	"github.com/NationalLibraryOfNorway/veidemann/ooshandler/internal/oosurl"
)

const maxLabelBytes = oosurl.MaxLabelBytes

type discovery struct {
	hostname string
	root     string
	labels   []label
}

type label struct {
	Key   string `rethinkdb:"key"`
	Value string `rethinkdb:"value"`
}

func provenanceURL(raw string) string {
	if raw == "" {
		return ""
	}
	value, _ := oosurl.Provenance(raw)
	return value
}

func discoveryLabels(uri *frontierV1.QueuedUri) []label {
	var labels []label
	for _, field := range [...]label{
		{Key: "referrer", Value: provenanceURL(uri.GetReferrer())},
		{Key: "seed", Value: provenanceURL(uri.GetSeedUri())},
		{Key: "discovery-path", Value: uri.GetDiscoveryPath()},
		{Key: "execution-id", Value: uri.GetExecutionId()},
		{Key: "job-execution-id", Value: uri.GetJobExecutionId()},
	} {
		if field.Value != "" && len(field.Value) <= maxLabelBytes {
			labels = append(labels, field)
		}
	}
	return labels
}
