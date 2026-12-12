package coreconn

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadRunfile(t *testing.T) {
	tests := []struct {
		name       string
		content    *string // nil: no serve.json at all
		want       Runfile
		notRunning bool
		wantErr    bool
	}{
		{name: "no file means serve is not running", content: nil, notRunning: true},
		{name: "valid file", content: ptr(`{"pid":12345,"port":4000,"token":"secret"}`), want: Runfile{PID: 12345, Port: 4000, Token: "secret"}},
		{name: "broken JSON", content: ptr(`{"pid":`), wantErr: true},
		{name: "no token", content: ptr(`{"pid":1,"port":4000}`), wantErr: true},
		{name: "no port", content: ptr(`{"pid":1,"token":"t"}`), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.content != nil {
				if err := os.WriteFile(filepath.Join(dir, "serve.json"), []byte(*tt.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, err := ReadRunfile(dir)

			if tt.notRunning {
				if !errors.Is(err, ErrNotRunning) {
					t.Fatalf("err = %v, want ErrNotRunning", err)
				}
				return
			}
			if tt.wantErr {
				if err == nil || errors.Is(err, ErrNotRunning) {
					t.Fatalf("err = %v, want a parse error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func ptr(s string) *string { return &s }
