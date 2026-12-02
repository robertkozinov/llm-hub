package catalog

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A failed update leaves the copy that was there; only a full, valid catalog replaces it.
func TestUpdate(t *testing.T) {
	full := mustRead(t, "testdata/api.json")
	tests := []struct {
		name    string
		handler http.HandlerFunc
		wantErr bool
	}{
		{"ok", func(w http.ResponseWriter, r *http.Request) { w.Write(full) }, false},
		{"server error", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }, true},
		{"cut short", func(w http.ResponseWriter, r *http.Request) { w.Write(full[:len(full)/2]) }, true},
		{"empty catalog", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{}`) }, true},
		{"too large", func(w http.ResponseWriter, r *http.Request) {
			w.Write(bytes.Repeat([]byte(" "), 1<<10))
			w.Write(full)
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			t.Cleanup(srv.Close)
			dir := t.TempDir()
			path := filepath.Join(dir, FileName)
			old := []byte(`{"old":{"models":{"m":{}}}}` + "\n")
			os.WriteFile(path, old, 0o600)

			u := Updater{Client: srv.Client(), URL: srv.URL, MaxBytes: int64(len(full)) + 100}
			err := u.Update(context.Background(), dir)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error %v", err, tt.wantErr)
			}
			got, _ := os.ReadFile(path)
			if tt.wantErr {
				if !bytes.Equal(got, old) {
					t.Errorf("the old copy was replaced:\n%s", got)
				}
				return
			}
			if !strings.Contains(string(got), `"gpt-4o"`) || strings.Contains(string(got), "description") {
				t.Errorf("the new copy is not the trimmed download:\n%s", got)
			}
			if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
				t.Errorf("mode %o, want 600", info.Mode().Perm())
			}
			if leftovers, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(leftovers) != 0 {
				t.Errorf("temporary files left: %v", leftovers)
			}
		})
	}
}
