package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

const (
	defaultLogLimit = 100
	maxLogLimit     = 1000
)

type logRow struct {
	ID               int64     `json:"id"`
	CreatedAt        time.Time `json:"created_at"`
	Provider         string    `json:"provider"`
	Model            string    `json:"model"`
	Client           string    `json:"client"`
	Stream           bool      `json:"stream"`
	Status           int       `json:"status"`
	ErrorCode        *string   `json:"error_code"`
	PromptTokens     *int64    `json:"prompt_tokens"`
	CompletionTokens *int64    `json:"completion_tokens"`
	UsageEstimated   bool      `json:"usage_estimated"` // tokens and cost are approximate
	CostUSD          *float64  `json:"cost_usd"`        // null: the price is unknown
	FirstTokenMS     *int64    `json:"first_token_ms"`
	LatencyMS        int64     `json:"latency_ms"`
}

// listLog: GET /api/log?since=24h&limit=100&before=<id>, newest first.
// For the next page, pass the smallest id of this one as before.
func (s *Server) listLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	since, apiErr := parseSince(q.Get("since"))
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	limit, apiErr := parseInt(q.Get("limit"), "limit", defaultLogLimit, 1, maxLogLimit)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	before, apiErr := parseInt(q.Get("before"), "before", 0, 1, -1)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	entries, err := s.DB.Log(r.Context(), store.LogQuery{Since: since, BeforeID: int64(before), Limit: limit})
	if err != nil {
		s.internalError(w, "read request log", err)
		return
	}
	rows := make([]logRow, len(entries))
	for i, e := range entries {
		rows[i] = logRow{
			ID: e.ID, CreatedAt: e.CreatedAt.UTC(), Provider: e.Provider, Model: e.Model, Client: e.Client,
			Stream: e.Stream, Status: e.Status, PromptTokens: e.PromptTokens, CompletionTokens: e.CompletionTokens,
			UsageEstimated: e.UsageEstimated, CostUSD: e.CostUSD, FirstTokenMS: e.FirstTokenMS, LatencyMS: e.LatencyMS,
		}
		if e.ErrorCode != "" {
			rows[i].ErrorCode = &e.ErrorCode
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": rows})
}

type logGroupView struct {
	Key              string  `json:"key"`
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`           // sum of the known costs
	EstimatedCostUSD float64 `json:"estimated_cost_usd"` // the approximate part of cost_usd
	UnpricedRequests int64   `json:"unpriced_requests"`  // requests not in cost_usd: price unknown
	AvgLatencyMS     int64   `json:"avg_latency_ms"`
}

// logSummary: GET /api/log/summary?by=model|provider|client&since=24h, most expensive first.
func (s *Server) logSummary(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	by := q.Get("by")
	if by == "" {
		by = store.ByModel
	}
	if by != store.ByModel && by != store.ByProvider && by != store.ByClient {
		writeError(w, badRequest("invalid_parameter", "by must be model, provider or client"))
		return
	}
	since, apiErr := parseSince(q.Get("since"))
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	groups, err := s.DB.LogSummary(r.Context(), by, since)
	if err != nil {
		s.internalError(w, "summarize request log", err)
		return
	}
	data := make([]logGroupView, len(groups))
	for i, g := range groups {
		data[i] = logGroupView(g)
	}
	writeJSON(w, http.StatusOK, map[string]any{"by": by, "data": data})
}

// parseSince reads a period back from now: a Go duration ("90m", "24h") or days ("7d").
// Empty means the whole log.
func parseSince(v string) (time.Time, *llm.APIError) {
	if v == "" {
		return time.Time{}, nil
	}
	var d time.Duration
	var err error
	if days, ok := strings.CutSuffix(v, "d"); ok {
		var n int
		n, err = strconv.Atoi(days)
		d = time.Duration(n) * 24 * time.Hour
	} else {
		d, err = time.ParseDuration(v)
	}
	if err != nil || d <= 0 {
		return time.Time{}, badRequest("invalid_parameter", `since must be a period like "90m", "24h" or "7d"`)
	}
	return time.Now().Add(-d), nil
}

// parseInt reads a query parameter between lo and hi (hi < 0: no upper bound).
func parseInt(v, name string, def, lo, hi int) (int, *llm.APIError) {
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || (hi >= 0 && n > hi) {
		msg := name + " must be a whole number from " + strconv.Itoa(lo)
		if hi >= 0 {
			msg += " to " + strconv.Itoa(hi)
		}
		return 0, badRequest("invalid_parameter", msg)
	}
	return n, nil
}
