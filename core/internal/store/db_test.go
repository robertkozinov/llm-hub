package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func openTest(t *testing.T) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "LLM Hub", "llmhub.db") // a space, as in Application Support
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

func TestOpen_CreatesPrivateFiles(t *testing.T) {
	_, path := openTest(t)

	tests := []struct {
		name string
		path string
		want os.FileMode
	}{
		{"directory", filepath.Dir(path), 0o700},
		{"database", path, 0o600},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info, err := os.Stat(tt.path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != tt.want {
				t.Errorf("mode %o, want %o", got, tt.want)
			}
		})
	}
}

func TestOpen_AppliesSchema(t *testing.T) {
	db, _ := openTest(t)

	rows, err := db.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	// Figure 4 of the report plus the gateway tables of ADR 8.
	for _, want := range []string{
		"provider", "model", "local_model", "skill", "conversation", "message",
		"mcp_catalog_entry", "mcp_server", "mcp_tool", "tool_call", "request_log",
		"gateway_token", "setting",
	} {
		if !slices.Contains(tables, want) {
			t.Errorf("table %q is missing, have %v", want, tables)
		}
	}
}

func TestOpen_Twice(t *testing.T) {
	_, path := openTest(t)

	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	db.Close()
}

func TestOpen_Pragmas(t *testing.T) {
	db, _ := openTest(t)

	tests := []struct {
		pragma string
		want   string
	}{
		{"foreign_keys", "1"},
		{"journal_mode", "wal"},
		{"busy_timeout", "5000"},
	}
	for _, tt := range tests {
		t.Run(tt.pragma, func(t *testing.T) {
			var got string
			if err := db.db.QueryRow("PRAGMA " + tt.pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
