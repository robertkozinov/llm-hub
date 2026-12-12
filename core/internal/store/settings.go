package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Setting returns a value the user has set; ok is false when the default from code applies.
func (d *DB) Setting(ctx context.Context, key string) (value string, ok bool, err error) {
	err = d.db.QueryRowContext(ctx, `SELECT value FROM setting WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// Keys of the settings table. A missing row means the default from package defaults.
const (
	SettingShutdownTimeout = "serve.shutdown_timeout"
	// The command that starts the integrations service; unset: serve does not start it.
	SettingIntegrationsCommand = "integrations.command"
)

// TimeoutSettings are the keys of the general provider timeouts for a kind ("cloud", "local").
func TimeoutSettings(kind string) (firstByte, idle string) {
	return kind + ".first_byte_timeout", kind + ".idle_timeout"
}

// DurationSetting reads a Go duration ("90s", "5m"). A value that is not a positive
// duration is an error, so that a typo is reported instead of silently ignored.
func (d *DB) DurationSetting(ctx context.Context, key string) (time.Duration, bool, error) {
	v, ok, err := d.Setting(ctx, key)
	if err != nil || !ok {
		return 0, false, err
	}
	dur, err := ParseDuration(v)
	if err != nil {
		return 0, false, fmt.Errorf("setting %s = %q: %w", key, v, err)
	}
	return dur, true, nil
}

// ParseDuration is the rule for a duration setting, checked again when it is read
// because the row may have been written by hand.
func ParseDuration(v string) (time.Duration, error) {
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, errors.New("want a positive duration like 90s or 5m")
	}
	return d, nil
}

func (d *DB) SetSetting(ctx context.Context, key, value string) error {
	_, err := d.db.ExecContext(ctx, `INSERT INTO setting (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// DeleteSetting brings back the default; a key that is not set is not an error.
func (d *DB) DeleteSetting(ctx context.Context, key string) error {
	_, err := d.db.ExecContext(ctx, `DELETE FROM setting WHERE key = ?`, key)
	return err
}
