package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

type Provider struct {
	ID          int64
	Code        string
	Name        string
	Kind        string // provider.KindCloud or provider.KindLocal
	BaseURL     string
	KeychainRef string // empty: no key
	Enabled     bool
	Builtin     bool
	// nil: not set by the user, the default applies (ADR 11).
	FirstByteTimeout *time.Duration
	IdleTimeout      *time.Duration
}

const providerColumns = `id, code, name, kind, base_url, coalesce(keychain_ref, ''),
	is_enabled, is_builtin, first_byte_timeout_ms, idle_timeout_ms`

func scanProvider(row interface{ Scan(...any) error }) (Provider, error) {
	var p Provider
	var firstByte, idle *int64
	err := row.Scan(&p.ID, &p.Code, &p.Name, &p.Kind, &p.BaseURL, &p.KeychainRef,
		&p.Enabled, &p.Builtin, &firstByte, &idle)
	p.FirstByteTimeout = msToDuration(firstByte)
	p.IdleTimeout = msToDuration(idle)
	return p, err
}

// SyncBuiltin adds the built-in providers that are missing and updates name, kind and
// address of the others. The key, the timeouts and is_enabled belong to the user and stay.
func (d *DB) SyncBuiltin(ctx context.Context, specs []provider.Spec) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		for _, s := range specs {
			_, err := tx.ExecContext(ctx, `
				INSERT INTO provider (code, name, kind, base_url, is_builtin) VALUES (?, ?, ?, ?, 1)
				ON CONFLICT (code) DO UPDATE SET
					name = excluded.name, kind = excluded.kind, base_url = excluded.base_url, is_builtin = 1`,
				s.Code, s.Name, s.Kind, s.BaseURL)
			if err != nil {
				return fmt.Errorf("built-in provider %s: %w", s.Code, err)
			}
		}
		return nil
	})
}

// Providers returns all providers ordered by code.
func (d *DB) Providers(ctx context.Context) ([]Provider, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT `+providerColumns+` FROM provider ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Provider
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d *DB) Provider(ctx context.Context, code string) (Provider, error) {
	p, err := scanProvider(d.db.QueryRowContext(ctx, `SELECT `+providerColumns+` FROM provider WHERE code = ?`, code))
	return p, providerErr(code, err)
}

// SaveProvider inserts or updates the provider by code and, unless models is nil,
// syncs its models in the same transaction. is_enabled and is_builtin are left as they are.
func (d *DB) SaveProvider(ctx context.Context, p Provider, models []Model) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `
			INSERT INTO provider (code, name, kind, base_url, keychain_ref, first_byte_timeout_ms, idle_timeout_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (code) DO UPDATE SET
				name = excluded.name, kind = excluded.kind, base_url = excluded.base_url,
				keychain_ref = excluded.keychain_ref,
				first_byte_timeout_ms = excluded.first_byte_timeout_ms, idle_timeout_ms = excluded.idle_timeout_ms
			RETURNING id`,
			p.Code, p.Name, p.Kind, p.BaseURL, nullString(p.KeychainRef),
			durationToMS(p.FirstByteTimeout), durationToMS(p.IdleTimeout),
		).Scan(&id)
		if err != nil {
			return fmt.Errorf("save provider %s: %w", p.Code, err)
		}
		if models == nil {
			return nil
		}
		return syncModels(ctx, tx, id, models)
	})
}

// RemoveProvider takes the key away and hides the provider's models. Models are never
// deleted while something points at them (ADR 11): a built-in provider and a custom one
// with history stay without a key; a custom one without history is deleted.
func (d *DB) RemoveProvider(ctx context.Context, code string) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		var id int64
		var builtin bool
		err := tx.QueryRowContext(ctx, `SELECT id, is_builtin FROM provider WHERE code = ?`, code).Scan(&id, &builtin)
		if err != nil {
			return providerErr(code, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE model SET available = 0 WHERE provider_id = ?`, id); err != nil {
			return err
		}

		keep := builtin
		if !builtin {
			// A table that starts pointing at model must be added here; until then
			// the foreign key makes the DELETE below fail instead of losing data.
			err := tx.QueryRowContext(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM model m WHERE m.provider_id = ? AND (
						EXISTS (SELECT 1 FROM conversation WHERE model_id = m.id) OR
						EXISTS (SELECT 1 FROM request_log WHERE model_id = m.id) OR
						EXISTS (SELECT 1 FROM local_model WHERE model_id = m.id)))`, id).Scan(&keep)
			if err != nil {
				return err
			}
		}
		if keep {
			_, err := tx.ExecContext(ctx, `UPDATE provider SET keychain_ref = NULL WHERE id = ?`, id)
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM model WHERE provider_id = ?`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM provider WHERE id = ?`, id)
		return err
	})
}

func providerErr(code string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("provider %s: %w", code, ErrNotFound)
	}
	return err
}

func (d *DB) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func durationToMS(d *time.Duration) any {
	if d == nil {
		return nil
	}
	return d.Milliseconds()
}

func msToDuration(ms *int64) *time.Duration {
	if ms == nil {
		return nil
	}
	d := time.Duration(*ms) * time.Millisecond
	return &d
}
