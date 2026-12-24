package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

func newLogCmd(dataDir *dataDirFlag) *cobra.Command {
	var since, by string
	var limit int
	cmd := &cobra.Command{
		Use:   "log",
		Short: "Show recent gateway requests, or a summary with --by",
		Long: "Show recent requests through the gateway: model, program, tokens, cost and timing.\n" +
			"The text of requests is never logged.\n\n" +
			"With --by model|provider|client, show totals per group instead.",
		Example: "  llmhub log\n  llmhub log --since 24h\n  llmhub log --by client --since 7d",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			q := url.Values{}
			if since != "" {
				q.Set("since", since)
			}
			out := cmd.OutOrStdout()
			if by != "" {
				q.Set("by", by)
				var res summaryResponse
				if err := c.do(cmd.Context(), http.MethodGet, "/api/log/summary?"+q.Encode(), nil, &res); err != nil {
					return err
				}
				return printSummary(out, res)
			}
			q.Set("limit", strconv.Itoa(limit))
			var res logResponse
			if err := c.do(cmd.Context(), http.MethodGet, "/api/log?"+q.Encode(), nil, &res); err != nil {
				return err
			}
			return printLog(out, res)
		},
	}
	cmd.Flags().StringVar(&since, "since", "", `only requests of this last period, like "90m", "24h" or "7d"`)
	cmd.Flags().StringVar(&by, "by", "", "summary per model, provider or client")
	cmd.Flags().IntVar(&limit, "limit", 50, "how many requests to show")
	return cmd
}

type logResponse struct {
	Data []struct {
		CreatedAt        time.Time `json:"created_at"`
		Provider         string    `json:"provider"`
		Model            string    `json:"model"`
		Client           string    `json:"client"`
		Stream           bool      `json:"stream"`
		Status           int       `json:"status"`
		ErrorCode        *string   `json:"error_code"`
		PromptTokens     *int64    `json:"prompt_tokens"`
		CompletionTokens *int64    `json:"completion_tokens"`
		UsageEstimated   bool      `json:"usage_estimated"`
		CostUSD          *float64  `json:"cost_usd"`
		FirstTokenMS     *int64    `json:"first_token_ms"`
		LatencyMS        int64     `json:"latency_ms"`
	} `json:"data"`
}

type summaryResponse struct {
	By   string       `json:"by"`
	Data []summaryRow `json:"data"`
}

type summaryRow struct {
	Key              string  `json:"key"`
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	EstimatedCostUSD float64 `json:"estimated_cost_usd"`
	UnpricedRequests int64   `json:"unpriced_requests"`
	AvgLatencyMS     int64   `json:"avg_latency_ms"`
}

func printLog(out io.Writer, res logResponse) error {
	if len(res.Data) == 0 {
		fmt.Fprintln(out, "No requests yet")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TIME\tMODEL\tCLIENT\tSTATUS\tTOKENS IN/OUT\tCOST\tFIRST\tTOTAL")
	// Oldest first, as in a terminal log.
	for i := len(res.Data) - 1; i >= 0; i-- {
		e := res.Data[i]
		model := "-"
		if e.Provider != "" {
			model = e.Provider + "/" + e.Model
		}
		status := strconv.Itoa(e.Status)
		if e.ErrorCode != nil {
			status += " " + *e.ErrorCode
		}
		approx, price := "", cost(e.CostUSD)
		if e.UsageEstimated {
			approx = "~"
			if e.CostUSD != nil {
				price = "~" + price
			}
		}
		first := "-"
		if e.FirstTokenMS != nil {
			first = ms(*e.FirstTokenMS)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s%s/%s\t%s\t%s\t%s\n",
			e.CreatedAt.Local().Format("01-02 15:04:05"), model, e.Client, status,
			approx, count(e.PromptTokens), count(e.CompletionTokens), price, first, ms(e.LatencyMS))
	}
	return tw.Flush()
}

func printSummary(out io.Writer, res summaryResponse) error {
	if len(res.Data) == 0 {
		fmt.Fprintln(out, "No requests yet")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "%s\tREQUESTS\tERRORS\tTOKENS IN/OUT\tCOST\tAVG TIME\n", map[string]string{
		"model": "MODEL", "provider": "PROVIDER", "client": "CLIENT"}[res.By])
	var total summaryRow
	someUnpriced, noneUnpriced := false, false
	for _, g := range res.Data {
		key := g.Key
		if key == "" || key == "/" {
			key = "(none)" // requests that failed before a provider was chosen
		}
		c := summaryCost(g)
		switch {
		case g.UnpricedRequests >= g.Requests:
			noneUnpriced = true
		case g.UnpricedRequests > 0:
			someUnpriced = true
		}
		total.Requests += g.Requests
		total.UnpricedRequests += g.UnpricedRequests
		total.CostUSD += g.CostUSD
		total.EstimatedCostUSD += g.EstimatedCostUSD
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d/%d\t%s\t%s\n", key, g.Requests, g.Errors,
			g.PromptTokens, g.CompletionTokens, c, ms(g.AvgLatencyMS))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(out, "Total cost: %s\n", summaryCost(total))
	if total.EstimatedCostUSD > 0 {
		fmt.Fprintf(out, "~ $%.4f of it is an estimate: interrupted streams do not report their tokens\n", total.EstimatedCostUSD)
	}
	if someUnpriced {
		fmt.Fprintln(out, "* some requests have no known price and are not counted")
	}
	if noneUnpriced {
		fmt.Fprintln(out, "- no request has a known price")
	}
	return nil
}

// summaryCost: "-" when no request of the row has a known price, so that an unknown
// price does not read as free; "*" when only some of them have one; "~" when a part of
// the cost is an estimate.
func summaryCost(g summaryRow) string {
	if g.UnpricedRequests >= g.Requests {
		return "-"
	}
	s := fmt.Sprintf("$%.4f", g.CostUSD)
	if g.EstimatedCostUSD > 0 {
		s = "~" + s
	}
	if g.UnpricedRequests > 0 {
		s += "*"
	}
	return s
}

func count(n *int64) string {
	if n == nil {
		return "-"
	}
	return strconv.FormatInt(*n, 10)
}

// cost leaves an unknown price as "?": it is not zero.
func cost(c *float64) string {
	if c == nil {
		return "?"
	}
	return fmt.Sprintf("$%.4f", *c)
}

func ms(n int64) string {
	return (time.Duration(n) * time.Millisecond).String()
}
