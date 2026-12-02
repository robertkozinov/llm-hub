package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func newKeysCmd(dataDir *dataDirFlag) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "Manage provider API keys (kept in the keychain)",
	}
	cmd.AddCommand(newKeysAddCmd(dataDir), newKeysListCmd(dataDir), newKeysRemoveCmd(dataDir))
	return cmd
}

// client finds the running serve: every keys command goes through it (ADR 11).
func (f *dataDirFlag) client() (*apiClient, error) {
	dir, _, err := f.resolve()
	if err != nil {
		return nil, err
	}
	return newAPIClient(dir)
}

func newKeysAddCmd(dataDir *dataDirFlag) *cobra.Command {
	var (
		baseURL   string
		fromStdin bool
		noCheck   bool
	)
	cmd := &cobra.Command{
		Use:   "add <provider>",
		Short: "Add or replace the API key of a provider",
		Long: "Add or replace the API key of a provider. The key is typed without echo, or read from\n" +
			"stdin with --stdin; it is never passed as an argument, so it stays out of the shell history.\n" +
			"A provider that is not built in needs its OpenAI-compatible address: --base-url.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			key, err := readKey(cmd, args[0], fromStdin)
			if err != nil {
				return err
			}
			var res struct {
				Models int `json:"models"`
			}
			req := map[string]any{"code": args[0], "base_url": baseURL, "api_key": key, "no_check": noCheck}
			if err := c.do(cmd.Context(), http.MethodPost, "/api/providers", req, &res); err != nil {
				return err
			}
			if noCheck {
				fmt.Fprintf(cmd.OutOrStdout(), "Saved the key of %s without checking it\n", args[0])
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Saved the key of %s, %s\n", args[0], plural(res.Models, "model"))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&baseURL, "base-url", "", "OpenAI-compatible address of a provider that is not built in")
	cmd.Flags().BoolVar(&fromStdin, "stdin", false, "read the key from stdin (for scripts)")
	cmd.Flags().BoolVar(&noCheck, "no-check", false, "save the key without asking the provider")
	return cmd
}

// readKey reads the key without echo from a terminal, or from stdin with --stdin.
func readKey(cmd *cobra.Command, code string, fromStdin bool) (string, error) {
	var key string
	switch f, isFile := cmd.InOrStdin().(*os.File); {
	case fromStdin:
		data, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 64<<10))
		if err != nil {
			return "", err
		}
		key = string(data)
	case isFile && term.IsTerminal(int(f.Fd())):
		fmt.Fprintf(cmd.ErrOrStderr(), "API key for %s: ", code)
		data, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", err
		}
		key = string(data)
	default:
		return "", errors.New("stdin is not a terminal: pass the key on stdin with --stdin")
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", errors.New("the API key is empty")
	}
	return key, nil
}

func newKeysListCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List providers and whether they have a key; keys are never shown",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var res struct {
				Data []struct {
					Code    string `json:"code"`
					Kind    string `json:"kind"`
					BaseURL string `json:"base_url"`
					Key     string `json:"key"`
					Models  int    `json:"models"`
				} `json:"data"`
			}
			if err := c.do(cmd.Context(), http.MethodGet, "/api/providers", nil, &res); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "PROVIDER\tKIND\tKEY\tMODELS\tADDRESS")
			for _, p := range res.Data {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", p.Code, p.Kind, strings.ReplaceAll(p.Key, "_", " "), p.Models, p.BaseURL)
			}
			return tw.Flush()
		},
	}
}

func newKeysRemoveCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <provider>",
		Short: "Remove the API key of a provider",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			if err := c.do(cmd.Context(), http.MethodDelete, "/api/providers/"+url.PathEscape(args[0]), nil, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed the key of %s\n", args[0])
			return nil
		},
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
