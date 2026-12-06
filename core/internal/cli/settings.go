package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

type settingView struct {
	Key             string  `json:"key"`
	Value           *string `json:"value"`
	Default         *string `json:"default"`
	RestartRequired bool    `json:"restart_required"`
}

func newSettingsCmd(dataDir *dataDirFlag) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "settings",
		Short: "Show and change gateway settings: timeouts and the integrations service command",
		Long: "Show and change gateway settings. Unset settings use the default.\n" +
			"Provider timeouts apply to the next request; serve.* and integrations.command\n" +
			"apply after llmhub serve is restarted.",
	}
	cmd.AddCommand(newSettingsListCmd(dataDir), newSettingsSetCmd(dataDir), newSettingsUnsetCmd(dataDir))
	return cmd
}

func newSettingsListCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List settings with their values and defaults",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var res struct {
				Data []settingView `json:"data"`
			}
			if err := c.do(cmd.Context(), http.MethodGet, "/api/settings", nil, &res); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "KEY\tVALUE\tDEFAULT\tAPPLIES")
			for _, s := range res.Data {
				applies := "now"
				if s.RestartRequired {
					applies = "on serve restart"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.Key, strOrDash(s.Value), strOrDash(s.Default), applies)
			}
			return tw.Flush()
		},
	}
}

func newSettingsSetCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:     "set <key> <value>",
		Short:   "Set a setting; quote a value with spaces",
		Example: "  llmhub settings set local.idle_timeout 10m\n  llmhub settings set integrations.command \"uv run llmhub-integrations\"",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var s settingView
			if err := c.do(cmd.Context(), http.MethodPut, "/api/settings/"+url.PathEscape(args[0]),
				map[string]string{"value": args[1]}, &s); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Set %s = %s\n", s.Key, strOrDash(s.Value))
			printRestartNote(cmd.OutOrStdout(), s)
			return nil
		},
	}
}

func newSettingsUnsetCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "unset <key>",
		Short: "Unset a setting: the default applies again",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var s settingView
			if err := c.do(cmd.Context(), http.MethodDelete, "/api/settings/"+url.PathEscape(args[0]), nil, &s); err != nil {
				return err
			}
			if s.Default != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "Unset %s: the default %s applies\n", s.Key, *s.Default)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Unset %s\n", s.Key)
			}
			printRestartNote(cmd.OutOrStdout(), s)
			return nil
		},
	}
}

func printRestartNote(out io.Writer, s settingView) {
	if s.RestartRequired {
		fmt.Fprintln(out, "This takes effect when you restart llmhub serve")
	}
}

func strOrDash(s *string) string {
	return orDash(s, func(v string) string { return v })
}
