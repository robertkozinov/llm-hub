package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

var ErrTokenNameTaken = errors.New("token name is taken")

// Token is a gateway password as the list shows it. The password itself is never
// stored: only its hash, shown once on creation (ADR 4).
type Token struct {
	Name      string
	Prefix    string // the start of the password, to tell passwords apart
	CreatedAt time.Time
}

func (d *DB) AddToken(ctx context.Context, name string, hash [32]byte, prefix string) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM gateway_token WHERE name = ?)`, name).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return fmt.Errorf("%w: %s", ErrTokenNameTaken, name)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO gateway_token (name, hash, prefix, created_at) VALUES (?, ?, ?, ?)`,
			name, hex.EncodeToString(hash[:]), prefix, time.Now().UnixMilli())
		return err
	})
}

// Tokens returns the passwords ordered by name.
func (d *DB) Tokens(ctx context.Context) ([]Token, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT name, prefix, created_at FROM gateway_token ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
		var ms int64
		if err := rows.Scan(&t.Name, &t.Prefix, &ms); err != nil {
			return nil, err
		}
		t.CreatedAt = time.UnixMilli(ms)
		out = append(out, t)
	}
	return out, rows.Err()
}

// TokenHashes maps the sha256 of every password to its name.
func (d *DB) TokenHashes(ctx context.Context) (map[[32]byte]string, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT name, hash FROM gateway_token`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[[32]byte]string{}
	for rows.Next() {
		var name, hexHash string
		if err := rows.Scan(&name, &hexHash); err != nil {
			return nil, err
		}
		var h [32]byte
		if n, err := hex.Decode(h[:], []byte(hexHash)); err != nil || n != len(h) {
			return nil, fmt.Errorf("token %s: broken hash in the database", name)
		}
		out[h] = name
	}
	return out, rows.Err()
}

func (d *DB) RemoveToken(ctx context.Context, name string) error {
	res, err := d.db.ExecContext(ctx, `DELETE FROM gateway_token WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("token %s: %w", name, ErrNotFound)
	}
	return nil
}
