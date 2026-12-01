package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Model is a model of a provider. Pointer fields are nil when the value is unknown:
// an unknown price is not a zero price (ADR 5).
type Model struct {
	Provider       string // provider code
	Name           string // as the provider knows it, without "<code>/"
	DisplayName    string
	Kind           string
	ContextLength  *int64
	MaxOutput      *int64
	InputPrice     *float64 // USD per 1M tokens
	OutputPrice    *float64
	CacheReadPrice *float64
	ToolCall       *bool
	Reasoning      *bool
	Attachment     *bool
	Deprecated     bool
	Favorite       bool
	Available      bool
}

// SyncModels makes models the provider's list of available models: they are inserted
// or updated by name, the rest are marked unavailable. Rows are never deleted, so ids,
// favorites and references from history survive.
func (d *DB) SyncModels(ctx context.Context, code string, models []Model) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM provider WHERE code = ?`, code).Scan(&id); err != nil {
			return providerErr(code, err)
		}
		return syncModels(ctx, tx, id, models)
	})
}

func syncModels(ctx context.Context, tx *sql.Tx, providerID int64, models []Model) error {
	if _, err := tx.ExecContext(ctx, `UPDATE model SET available = 0 WHERE provider_id = ?`, providerID); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO model (provider_id, model_name, display_name, kind, context_length, max_output,
			input_price, output_price, cache_read_price, tool_call, reasoning, attachment, deprecated, available)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)
		ON CONFLICT (provider_id, model_name) DO UPDATE SET
			display_name = excluded.display_name, kind = excluded.kind,
			context_length = excluded.context_length, max_output = excluded.max_output,
			input_price = excluded.input_price, output_price = excluded.output_price,
			cache_read_price = excluded.cache_read_price,
			tool_call = excluded.tool_call, reasoning = excluded.reasoning, attachment = excluded.attachment,
			deprecated = excluded.deprecated, available = 1`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, m := range models {
		_, err := stmt.ExecContext(ctx, providerID, m.Name, nullString(m.DisplayName), nullString(m.Kind),
			m.ContextLength, m.MaxOutput, m.InputPrice, m.OutputPrice, m.CacheReadPrice,
			m.ToolCall, m.Reasoning, m.Attachment, m.Deprecated)
		if err != nil {
			return fmt.Errorf("model %s: %w", m.Name, err)
		}
	}
	return nil
}

// Models returns the available models of the provider, or of all providers when code is empty,
// ordered by provider code and model name.
func (d *DB) Models(ctx context.Context, code string) ([]Model, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT p.code, m.model_name, coalesce(m.display_name, ''), coalesce(m.kind, ''),
			m.context_length, m.max_output, m.input_price, m.output_price, m.cache_read_price,
			m.tool_call, m.reasoning, m.attachment, m.deprecated, m.favorite, m.available
		FROM model m JOIN provider p ON p.id = m.provider_id
		WHERE m.available = 1 AND (?1 = '' OR p.code = ?1)
		ORDER BY p.code, m.model_name`, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Model
	for rows.Next() {
		var m Model
		err := rows.Scan(&m.Provider, &m.Name, &m.DisplayName, &m.Kind,
			&m.ContextLength, &m.MaxOutput, &m.InputPrice, &m.OutputPrice, &m.CacheReadPrice,
			&m.ToolCall, &m.Reasoning, &m.Attachment, &m.Deprecated, &m.Favorite, &m.Available)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
