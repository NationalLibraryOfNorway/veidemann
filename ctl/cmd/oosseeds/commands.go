// Copyright 2026 National Library of Norway.
// SPDX-License-Identifier: Apache-2.0

package oosseeds

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/net/idna"
	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/NationalLibraryOfNorway/veidemann/api/config/v1"
	"github.com/NationalLibraryOfNorway/veidemann/ctl/connection"
)

type operation func(*cobra.Command, pb.OosSeedsClient) error

func command(short string, run operation) *cobra.Command {
	return &cobra.Command{Use: "oos-seeds", Short: short, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			conn, err := connection.Connect()
			if err != nil {
				return err
			}
			defer func() { _ = conn.Close() }()
			return run(cmd, pb.NewOosSeedsClient(conn))
		}}
}

func Export() *cobra.Command {
	parent := &cobra.Command{Use: "export", Short: "Export data from Veidemann", GroupID: "advanced"}
	var suffix, file string
	cmd := command("Export discovered seeds as JSON Lines", func(cmd *cobra.Command, client pb.OosSeedsClient) (err error) {
		normalized, err := domain(suffix)
		if err != nil {
			return err
		}
		output := cmd.OutOrStdout()
		if file != "-" {
			f, e := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, f.Close()) }()
			output = f
		}
		return export(cmd.Context(), client, normalized, output)
	})
	cmd.Flags().StringVar(&suffix, "domain-suffix", "", "Only include this domain and its subdomains")
	cmd.Flags().StringVarP(&file, "out-file", "o", "-", "New output file or - for stdout")
	parent.AddCommand(cmd)
	return parent
}

func Purge() *cobra.Command {
	parent := &cobra.Command{Use: "purge", Short: "Remove discoveries from Veidemann", GroupID: "advanced"}
	var suffix string
	var all, dry bool
	cmd := command("Preview or remove discovered seeds, allowing rediscovery", func(cmd *cobra.Command, client pb.OosSeedsClient) error {
		normalized, err := domain(suffix)
		if err != nil {
			return err
		}
		if !all && normalized == "" {
			return errors.New("specify either --all or a nonempty --domain-suffix")
		}
		return purge(cmd.Context(), client, normalized, dry, cmd.OutOrStdout(), cmd.ErrOrStderr())
	})
	cmd.Flags().StringVar(&suffix, "domain-suffix", "", "Match this domain and its subdomains")
	cmd.Flags().BoolVar(&all, "all", false, "Match all discoveries")
	cmd.Flags().BoolVar(&dry, "dry-run", true, "Preview matching URLs. Set to false to delete")
	cmd.MarkFlagsMutuallyExclusive("all", "domain-suffix")
	cmd.MarkFlagsOneRequired("all", "domain-suffix")
	parent.AddCommand(cmd)
	return parent
}

func domain(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	s, err := idna.Lookup.ToASCII(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(raw), "."), "."))
	if err != nil || s == "" || len(s) > 253 || strings.Trim(s, ".") != s || strings.Contains(s, "..") || strings.Trim(s, "0123456789.") == "" {
		return "", fmt.Errorf("invalid domain suffix %q", raw)
	}
	return strings.ToLower(s), nil
}

// Limit administrative work to two sequential batches per second per CLI.
type pacer struct{ next time.Time }

func (p *pacer) wait(ctx context.Context) error {
	if delay := time.Until(p.next); delay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	p.next = time.Now().Add(500 * time.Millisecond)
	return ctx.Err()
}

const rpcTimeout = time.Minute

func scan(ctx context.Context, client pb.OosSeedsClient, suffix string, keys bool, visit func([]*pb.ConfigObject) error) error {
	req := &pb.ListOosSeedsRequest{PageSize: 100, DomainSuffix: suffix, KeysOnly: keys}
	var pace pacer
	for {
		if err := pace.wait(ctx); err != nil {
			return err
		}
		call, cancel := context.WithTimeout(ctx, rpcTimeout)
		page, err := client.List(call, req)
		cancel()
		if err != nil {
			return err
		}
		if err := visit(page.Seeds); err != nil {
			return err
		}
		if page.Next == nil {
			return nil
		}
		req.Before = page.Next
	}
}

func export(ctx context.Context, client pb.OosSeedsClient, suffix string, out io.Writer) error {
	w := bufio.NewWriter(out)
	return scan(ctx, client, suffix, false, func(rows []*pb.ConfigObject) error {
		for _, row := range rows {
			data, err := protojson.Marshal(row)
			if err != nil {
				return err
			}
			if _, err = w.Write(append(data, '\n')); err != nil {
				return err
			}
		}
		return w.Flush()
	})
}

func purge(ctx context.Context, client pb.OosSeedsClient, suffix string, dry bool, out, log io.Writer) error {
	matched, deleted, skipped, failed := 0, 0, 0, 0
	err := scan(ctx, client, suffix, true, func(rows []*pb.ConfigObject) error {
		matched += len(rows)
		if len(rows) == 0 {
			return nil
		}
		req := &pb.DeleteOosSeedsRequest{}
		for _, row := range rows {
			if dry {
				if _, err := fmt.Fprintln(out, row.GetMeta().GetName()); err != nil {
					return err
				}
			} else {
				req.Items = append(req.Items, &pb.OosDiscovery{Id: row.Id, Created: row.GetMeta().GetCreated()})
			}
		}
		if dry {
			return nil
		}
		call, cancel := context.WithTimeout(ctx, rpcTimeout)
		defer cancel()
		res, err := client.Delete(call, req)
		if err != nil {
			return err
		}
		if len(res.Results) != len(rows) {
			return errors.New("incomplete purge response")
		}
		for _, r := range res.Results {
			switch {
			case r.Skipped:
				skipped++
			case r.Error != "":
				failed++
				_, _ = fmt.Fprintf(log, "%s: %s\n", r.Id, r.Error)
			default:
				deleted++
			}
		}
		return nil
	})
	_, _ = fmt.Fprintf(log, "dry-run=%t matched=%d deleted=%d skipped=%d failed=%d\n", dry, matched, deleted, skipped, failed)
	if err != nil {
		return err
	}
	if failed != 0 {
		return errors.New("some discoveries could not be deleted")
	}
	return nil
}
