package cli

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func newModelsCmd(dataDir *dataDirFlag) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "models",
		Short: "List and refresh the chat models of your providers",
	}
	cmd.AddCommand(newModelsListCmd(dataDir), newModelsSyncCmd(dataDir))
	return cmd
}

func newModelsListCmd(dataDir *dataDirFlag) *cobra.Command {
	var code string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List models; prices are USD per 1M tokens, \"-\" when unknown",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var res struct {
				Data []struct {
					ID            string   `json:"id"`
					ContextLength *int64   `json:"context_length"`
					InputPrice    *float64 `json:"input_price"`
					OutputPrice   *float64 `json:"output_price"`
					ToolCall      *bool    `json:"tool_call"`
					Deprecated    bool     `json:"deprecated"`
				} `json:"data"`
			}
			path := "/api/models"
			if code != "" {
				path += "?provider=" + url.QueryEscape(code)
			}
			if err := c.do(cmd.Context(), http.MethodGet, path, nil, &res); err != nil {
				return err
			}
			if len(res.Data) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No models yet: add a key with llmhub keys add <provider> or run llmhub models sync")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "MODEL\tCONTEXT\tINPUT\tOUTPUT\tTOOLS\t")
			for _, m := range res.Data {
				note := ""
				if m.Deprecated {
					note = "deprecated"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", m.ID, orDash(m.ContextLength, func(v int64) string { return strconv.FormatInt(v, 10) }),
					orDash(m.InputPrice, price), orDash(m.OutputPrice, price), orDash(m.ToolCall, yesNo), note)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&code, "provider", "", "only the models of this provider")
	return cmd
}

func newModelsSyncCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "sync [provider]",
		Short: "Refresh the model catalog and the model lists of providers",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			req := map[string]string{}
			if len(args) == 1 {
				req["provider"] = args[0]
			}
			var res struct {
				Catalog struct {
					Updated bool   `json:"updated"`
					Warning string `json:"warning"`
				} `json:"catalog"`
				Providers []struct {
					Code   string `json:"code"`
					Models int    `json:"models"`
					Error  string `json:"error"`
				} `json:"providers"`
			}
			if err := c.do(cmd.Context(), http.MethodPost, "/api/models/sync", req, &res); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			switch {
			case res.Catalog.Warning != "":
				fmt.Fprintln(out, "Warning:", res.Catalog.Warning)
			case res.Catalog.Updated:
				fmt.Fprintln(out, "Model catalog updated from models.dev")
			}
			for _, p := range res.Providers {
				if p.Error != "" {
					fmt.Fprintf(out, "%s: %s\n", p.Code, p.Error)
					continue
				}
				fmt.Fprintf(out, "%s: %s\n", p.Code, plural(p.Models, "model"))
			}
			return nil
		},
	}
}

func orDash[T any](v *T, format func(T) string) string {
	if v == nil {
		return "-"
	}
	return format(*v)
}

func price(v float64) string { return "$" + strconv.FormatFloat(v, 'f', -1, 64) }

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
