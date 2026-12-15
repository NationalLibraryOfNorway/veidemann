// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0

package oosseeds

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/NationalLibraryOfNorway/veidemann/api/config/v1"
)

type fake struct {
	pb.OosSeedsClient
	row     *pb.ConfigObject
	scans   []*pb.ListOosSeedsRequest
	deleted []*pb.OosDiscovery
}

func (f *fake) List(_ context.Context, req *pb.ListOosSeedsRequest, _ ...grpc.CallOption) (*pb.ListOosSeedsResponse, error) {
	f.scans = append(f.scans, proto.CloneOf(req))
	if req.Before == nil && !req.KeysOnly {
		return &pb.ListOosSeedsResponse{Next: &pb.OosDiscovery{Id: "cursor"}}, nil
	}
	return &pb.ListOosSeedsResponse{Seeds: []*pb.ConfigObject{f.row}}, nil
}

func (f *fake) Delete(_ context.Context, req *pb.DeleteOosSeedsRequest, _ ...grpc.CallOption) (*pb.OosResults, error) {
	f.deleted = append(f.deleted, req.Items...)
	return &pb.OosResults{Results: []*pb.OosResult{{Skipped: true}}}, nil
}

func discovery() *pb.ConfigObject {
	return &pb.ConfigObject{
		ApiVersion: "v1", Kind: pb.Kind_seed, Id: "key",
		Meta: &pb.Meta{Name: "http://example.com:81/", Created: timestamppb.New(time.UnixMilli(1234)),
			Label: []*pb.Label{{Key: "referrer", Value: "https://source.org/"}}},
		Spec: &pb.ConfigObject_Seed{Seed: &pb.Seed{}},
	}
}

func TestExportEmptyFirstPage(t *testing.T) {
	f := &fake{row: discovery()}
	var out bytes.Buffer
	require.NoError(t, export(t.Context(), f, "com", &out))
	require.Len(t, f.scans, 2)
	require.EqualValues(t, 100, f.scans[0].PageSize)
	require.Equal(t, "cursor", f.scans[1].Before.Id)
	require.Equal(t, "com", f.scans[1].DomainSuffix)
	var exported pb.ConfigObject
	require.NoError(t, protojson.Unmarshal(out.Bytes(), &exported))
	require.True(t, proto.Equal(f.row, &exported))
}

func TestPurge(t *testing.T) {
	cmd, _, err := Purge().Find([]string{"oos-seeds"})
	require.NoError(t, err)
	require.Equal(t, "true", cmd.Flag("dry-run").DefValue)
	f := &fake{row: discovery()}
	var out, log bytes.Buffer
	require.NoError(t, purge(t.Context(), f, "com", true, &out, &log))
	require.Equal(t, f.row.Meta.Name+"\n", out.String())
	require.Empty(t, f.deleted)
	require.True(t, f.scans[0].KeysOnly)
	require.NoError(t, purge(t.Context(), f, "com", false, &out, &log))
	require.Len(t, f.deleted, 1)
	require.Equal(t, "key", f.deleted[0].Id)
	require.True(t, proto.Equal(f.row.Meta.Created, f.deleted[0].Created))
	require.Contains(t, log.String(), "deleted=0 skipped=1 failed=0")
}

func TestDomain(t *testing.T) {
	for raw, want := range map[string]string{".COM": "com", "Bücher.Example.": "xn--bcher-kva.example"} {
		got, err := domain(raw)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	for _, bad := range []string{".", " ", "*", "*.com", "http://example.com", "a..b", "127.0.0.1", "host:80"} {
		_, err := domain(bad)
		require.Error(t, err, bad)
	}
}

func TestCancelledScan(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := new(fake)
	require.ErrorIs(t, export(ctx, f, "", io.Discard), context.Canceled)
	require.Empty(t, f.scans)
}
