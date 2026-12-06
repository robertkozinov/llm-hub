package cli

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func newLocalCmd(dataDir *dataDirFlag) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "local",
		Short: "Download models from Hugging Face into Ollama and manage them",
	}
	cmd.AddCommand(newLocalListCmd(dataDir), newLocalSearchCmd(dataDir), newLocalPullCmd(dataDir), newLocalRemoveCmd(dataDir))
	return cmd
}

func newLocalListCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List downloaded and downloading local models",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var res struct {
				Data []struct {
					ID           int64    `json:"id"`
					HFRepo       string   `json:"hf_repo"`
					Quantization *string  `json:"quantization"`
					Model        string   `json:"model"`
					Status       string   `json:"status"`
					Progress     *float64 `json:"progress"`
					SizeBytes    *int64   `json:"size_bytes"`
					Error        *string  `json:"error"`
				} `json:"data"`
			}
			if err := c.do(cmd.Context(), http.MethodGet, "/api/local-models", nil, &res); err != nil {
				return err
			}
			if len(res.Data) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No local models yet: find one with llmhub local search <query>")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tMODEL\tHF REPO\tQUANT\tSIZE\tSTATUS\t")
			for _, m := range res.Data {
				status := m.Status
				if m.Progress != nil && m.Status == "downloading" {
					status += fmt.Sprintf(" %.0f%%", *m.Progress*100)
				}
				note := ""
				if m.Error != nil {
					note = shorten(*m.Error, 60)
				}
				fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", m.ID, m.Model, m.HFRepo,
					orDash(m.Quantization, func(s string) string { return s }), orDash(m.SizeBytes, size), status, note)
			}
			return tw.Flush()
		},
	}
}

func newLocalSearchCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:     "search <query>",
		Short:   "Search Hugging Face for GGUF models Ollama can run",
		Example: "  llmhub local search llama-3.2",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var res struct {
				Data []struct {
					HFRepo        string   `json:"hf_repo"`
					Quantizations []string `json:"quantizations"`
					SizeBytes     *int64   `json:"size_bytes"`
					Downloads     *int64   `json:"downloads"`
				} `json:"data"`
			}
			if err := c.do(cmd.Context(), http.MethodGet, "/api/local-models/search?query="+url.QueryEscape(args[0]), nil, &res); err != nil {
				return err
			}
			if len(res.Data) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "Nothing found")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "HF REPO\tSIZE\tDOWNLOADS\tQUANTIZATIONS")
			for _, m := range res.Data {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", m.HFRepo, orDash(m.SizeBytes, size),
					orDash(m.Downloads, func(v int64) string { return strconv.FormatInt(v, 10) }),
					shorten(strings.Join(m.Quantizations, ", "), 60))
			}
			return tw.Flush()
		},
	}
}

func newLocalPullCmd(dataDir *dataDirFlag) *cobra.Command {
	var quant string
	cmd := &cobra.Command{
		Use:     "pull <hf_repo>",
		Short:   "Download a model from Hugging Face into Ollama, in the background",
		Example: "  llmhub local pull bartowski/Llama-3.2-3B-Instruct-GGUF --quant Q4_K_M",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			req := map[string]string{"hf_repo": args[0], "quantization": quant}
			if err := c.do(cmd.Context(), http.MethodPost, "/api/local-models", req, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Downloading %s in the background: watch it with llmhub local list\n", args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&quant, "quant", "", "quantization, like Q4_K_M; the service picks one if empty")
	return cmd
}

func newLocalRemoveCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <id>",
		Short: "Delete a local model from Ollama; the id is from llmhub local list",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := strconv.ParseInt(args[0], 10, 64); err != nil {
				return fmt.Errorf("%q is not a model id: see the ID column of llmhub local list", args[0])
			}
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			if err := c.do(cmd.Context(), http.MethodDelete, "/api/local-models/"+args[0], nil, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed the local model %s\n", args[0])
			return nil
		},
	}
}

// size formats bytes as GB or MB, the scale of model files.
func size(b int64) string {
	if b >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	}
	return fmt.Sprintf("%.0f MB", float64(b)/(1<<20))
}
