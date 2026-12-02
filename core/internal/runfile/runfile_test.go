package runfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteRead(t *testing.T) {
	dir := t.TempDir()
	want := Info{PID: 42, Port: 4000, Token: "llmhub_service"}
	if err := Write(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("Read = %+v, want %+v", got, want)
	}

	info, err := os.Stat(filepath.Join(dir, Name))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode %o, want 600: the file holds the service password", perm)
	}
}

// A file left by a killed serve is replaced, and its old mode does not leak into the new one.
func TestWrite_Overwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, Name)
	if err := os.WriteFile(path, []byte(`{"pid":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, Info{PID: 2, Port: 4001, Token: "t"}); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil || got.PID != 2 {
		t.Fatalf("Read = %+v, %v", got, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %o, want 600", info.Mode().Perm())
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(leftovers) != 0 {
		t.Errorf("temporary files left: %v", leftovers)
	}
}

func TestRead_Errors(t *testing.T) {
	tests := []struct {
		name    string
		content string // "" — no file
		notExit bool
	}{
		{"no file", "", true},
		{"not json", "{", false},
		{"no port", `{"pid":1,"token":"t"}`, false},
		{"no token", `{"pid":1,"port":4000}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.content != "" {
				if err := os.WriteFile(filepath.Join(dir, Name), []byte(tt.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := Read(dir)
			if err == nil {
				t.Fatal("want an error")
			}
			if errors.Is(err, fs.ErrNotExist) != tt.notExit {
				t.Errorf("errors.Is(err, fs.ErrNotExist) = %v, want %v (err: %v)", !tt.notExit, tt.notExit, err)
			}
		})
	}
}

func TestRemove(t *testing.T) {
	dir := t.TempDir()
	if err := Remove(dir); err != nil {
		t.Errorf("Remove without a file: %v, want nil", err)
	}
	if err := Write(dir, Info{PID: 1, Port: 1, Token: "t"}); err != nil {
		t.Fatal(err)
	}
	if err := Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("file still there: %v", err)
	}
}
