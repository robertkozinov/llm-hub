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

// SQLite creates -wal and -shm with the mode of the database file, so the file mode
// is what keeps them private; the directory may belong to the user (--data-dir).
func TestOpen_FileModes(t *testing.T) {
	tests := []struct {
		name     string
		dirMode  os.FileMode // 0: the directory does not exist
		fileMode os.FileMode // 0: the database does not exist
		wantDir  os.FileMode
	}{
		{"new directory", 0, 0, 0o700},
		{"open directory stays open", 0o755, 0, 0o755},
		{"existing open database", 0o755, 0o644, 0o755},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			path := filepath.Join(dir, "llmhub.db")
			if tt.dirMode != 0 {
				mustMkdir(t, dir, tt.dirMode)
			}
			if tt.fileMode != 0 {
				if err := os.WriteFile(path, nil, tt.fileMode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, tt.fileMode); err != nil { // WriteFile's mode is masked by umask
					t.Fatal(err)
				}
			}

			db, err := Open(context.Background(), path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mustExec(t, db, `INSERT INTO setting (key, value) VALUES ('k', 'v')`) // makes SQLite write the -wal file

			wantMode(t, dir, tt.wantDir)
			wantMode(t, path, 0o600)
			wantMode(t, path+"-wal", 0o600)
			wantMode(t, path+"-shm", 0o600)
		})
	}
}

func mustMkdir(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(dir, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, mode); err != nil { // MkdirAll's mode is masked by umask
		t.Fatal(err)
	}
}

func wantMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s: mode %o, want %o", filepath.Base(path), got, want)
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
