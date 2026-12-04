package cli

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// status works without a running serve: "not running" is one of its answers.
func newStatusCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show whether the gateway runs, where its data is, and which providers have keys",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, _, err := dataDir.resolve()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			var res struct {
				Providers []struct {
					Code   string `json:"code"`
					Kind   string `json:"kind"`
					Key    string `json:"key"`
					Models int    `json:"models"`
				} `json:"providers"`
				RequestLog struct {
					Dropped uint64 `json:"dropped"`
				} `json:"request_log"`
			}
			c, err := newAPIClient(dir)
			if err == nil {
				err = c.do(cmd.Context(), http.MethodGet, "/api/status", nil, &res)
			}
			if errors.Is(err, errNotRunning) {
				fmt.Fprintln(out, "Gateway:   not running (start it with llmhub serve)")
				fmt.Fprintln(out, "Database: ", filepath.Join(dir, dbName))
				return nil
			}
			if err != nil {
				return err
			}

			fmt.Fprintf(out, "Gateway:   running on %s/v1\n", c.base)
			fmt.Fprintln(out, "Database: ", filepath.Join(dir, dbName))
			fmt.Fprintln(out, "Providers:")
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			for _, p := range res.Providers {
				switch p.Key {
				case "missing":
					fmt.Fprintf(tw, "  %s\tno key\trun: llmhub keys add %s\n", p.Code, p.Code)
				case "unavailable":
					fmt.Fprintf(tw, "  %s\tkeychain refused\tunlock the keychain and restart llmhub serve\n", p.Code)
				case "not_needed":
					fmt.Fprintf(tw, "  %s\tlocal\t%s\n", p.Code, plural(p.Models, "model"))
				default:
					fmt.Fprintf(tw, "  %s\tkey set\t%s\n", p.Code, plural(p.Models, "model"))
				}
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			if n := res.RequestLog.Dropped; n > 0 {
				fmt.Fprintf(out, "Request log: %d entries lost since start (the database could not keep up)\n", n)
			}
			return nil
		},
	}
}
