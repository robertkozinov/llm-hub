package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// LogEntry is one request through /v1 (ADR 6). It never holds the text of the request
// or the answer. Pointer fields are nil when the value is unknown.
type LogEntry struct {
	ID        int64 // set by the database
	CreatedAt time.Time
	Provider  string // provider code as the request named it; empty if the request never got that far
	Model     string // model name without "<provider>/"
	Client    string // the name of the gateway password, or "llmhub" for the service password
	Token     string // the name of the gateway password; empty for the service password
	Stream    bool
	// ConversationID is set for the requests of the agent loop (decision 13); zero for /v1.
	ConversationID int64
	Status         int    // HTTP status sent to the client; 499 if the client left before it
	ErrorCode      string // empty on success

	PromptTokens     *int64
	CompletionTokens *int64
	// CachedTokens is the part of PromptTokens read from the provider's cache.
	// It only changes the cost and is not stored.
	CachedTokens int64
	// UsageEstimated: the stream was interrupted and the token counts, and so the cost,
	// are approximate (ADR 18).
	UsageEstimated bool

	FirstTokenMS *int64 // streams only: time to the first chunk
	LatencyMS    int64

	// CostUSD is computed by AddLog from the model's prices at the time of the request
	// and is only read back; nil when a price or the token counts are unknown.
	CostUSD *float64
}

// AddLog writes entries in one transaction. model_id and the cost come from the model
// table: a model the gateway has never listed gets neither, which is not an error.
// Cached prompt tokens cost cache_read_price, or input_price if that is unknown.
func (d *DB) AddLog(ctx context.Context, entries []LogEntry) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO request_log (created_at, provider, model, model_id, client, gateway_token_id, stream,
				status_code, error_code, prompt_tokens, completion_tokens, first_token_ms, latency_ms, cost_usd,
				conversation_id, usage_estimated)
			SELECT ?1, ?2, ?3, m.id, ?4, (SELECT id FROM gateway_token WHERE name = ?5), ?6,
				?7, ?8, ?9, ?10, ?11, ?12,
				CASE WHEN ?9 IS NULL OR ?10 IS NULL OR m.input_price IS NULL OR m.output_price IS NULL THEN NULL
				ELSE ((?9 - ?13) * m.input_price + ?13 * coalesce(m.cache_read_price, m.input_price)
					+ ?10 * m.output_price) / 1e6 END,
				-- a conversation deleted while its request ran must not fail the whole batch
				(SELECT id FROM conversation WHERE id = ?14), ?15
			FROM (SELECT 1)
			LEFT JOIN provider p ON p.code = ?2
			LEFT JOIN model m ON m.provider_id = p.id AND m.model_name = ?3`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, e := range entries {
			_, err := stmt.ExecContext(ctx, e.CreatedAt.UnixMilli(), nullString(e.Provider), nullString(e.Model),
				e.Client, nullString(e.Token), e.Stream, e.Status, nullString(e.ErrorCode),
				e.PromptTokens, e.CompletionTokens, e.FirstTokenMS, e.LatencyMS, e.CachedTokens, e.ConversationID,
				e.UsageEstimated)
			if err != nil {
				return fmt.Errorf("request log: %w", err)
			}
		}
		return nil
	})
}

type LogQuery struct {
	Since    time.Time // zero: from the start
	BeforeID int64     // zero: from the newest; else rows with a smaller id, for paging
	Limit    int
}

// Log returns entries newest first.
func (d *DB) Log(ctx context.Context, q LogQuery) ([]LogEntry, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT id, created_at, coalesce(provider, ''), coalesce(model, ''), coalesce(client, ''),
			coalesce((SELECT name FROM gateway_token WHERE id = gateway_token_id), ''), stream,
			coalesce(status_code, 0), coalesce(error_code, ''), prompt_tokens, completion_tokens,
			first_token_ms, coalesce(latency_ms, 0), cost_usd, usage_estimated
		FROM request_log
		WHERE created_at >= ?1 AND (?2 = 0 OR id < ?2)
		ORDER BY id DESC
		LIMIT ?3`, sinceMS(q.Since), q.BeforeID, q.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LogEntry{}
	for rows.Next() {
		var e LogEntry
		var ms int64
		err := rows.Scan(&e.ID, &ms, &e.Provider, &e.Model, &e.Client, &e.Token, &e.Stream,
			&e.Status, &e.ErrorCode, &e.PromptTokens, &e.CompletionTokens, &e.FirstTokenMS, &e.LatencyMS, &e.CostUSD,
			&e.UsageEstimated)
		if err != nil {
			return nil, err
		}
		e.CreatedAt = time.UnixMilli(ms)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Group keys of LogSummary.
const (
	ByModel    = "model"
	ByProvider = "provider"
	ByClient   = "client"
)

type LogGroup struct {
	Key              string // "<provider>/<model>", a provider code or a client name
	Requests         int64
	Errors           int64 // requests with an error code, client_closed included
	PromptTokens     int64
	CompletionTokens int64
	CostUSD          float64 // sum of the known costs
	EstimatedCostUSD float64 // the part of CostUSD made of estimated token counts
	UnpricedRequests int64   // requests whose cost is unknown and not in CostUSD
	AvgLatencyMS     int64
}

// LogSummary groups the entries since the given time, most expensive first.
func (d *DB) LogSummary(ctx context.Context, by string, since time.Time) ([]LogGroup, error) {
	var key string
	switch by {
	case ByModel:
		key = `coalesce(provider, '') || '/' || coalesce(model, '')`
	case ByProvider:
		key = `coalesce(provider, '')`
	case ByClient:
		key = `coalesce(client, '')`
	default:
		return nil, fmt.Errorf("unknown group %q", by)
	}
	rows, err := d.db.QueryContext(ctx, `
		SELECT `+key+` AS k, count(*), count(error_code), coalesce(sum(prompt_tokens), 0),
			coalesce(sum(completion_tokens), 0), coalesce(sum(cost_usd), 0),
			coalesce(sum(cost_usd) FILTER (WHERE usage_estimated), 0), count(*) - count(cost_usd),
			CAST(coalesce(avg(latency_ms), 0) AS INTEGER)
		FROM request_log
		WHERE created_at >= ?
		GROUP BY k
		ORDER BY 6 DESC, 2 DESC, k`, sinceMS(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LogGroup{}
	for rows.Next() {
		var g LogGroup
		err := rows.Scan(&g.Key, &g.Requests, &g.Errors, &g.PromptTokens, &g.CompletionTokens,
			&g.CostUSD, &g.EstimatedCostUSD, &g.UnpricedRequests, &g.AvgLatencyMS)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func sinceMS(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
