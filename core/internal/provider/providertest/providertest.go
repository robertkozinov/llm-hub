// Package providertest is test support for provider adapters: golden files and a
// fake provider that records what the adapter sent.
package providertest

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// update rewrites golden files: go test ./... -update, then read the diff.
var update = flag.Bool("update", false, "rewrite golden files")

// Golden compares got, a JSON value, with the file, or writes the file with -update.
func Golden(t *testing.T, path string, got any) {
	t.Helper()
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update to create it)", err)
	}
	if !bytes.Equal(normalize(t, want), normalize(t, b)) {
		t.Errorf("%s differs (go test -update rewrites it)\nwant: %s\n got: %s", path, want, b)
	}
}

// RawJSON makes a byte slice of JSON encode as itself in Golden.
func RawJSON(t *testing.T, b []byte) json.RawMessage {
	t.Helper()
	if !json.Valid(b) {
		t.Fatalf("not JSON: %s", b)
	}
	return b
}

func normalize(t *testing.T, b []byte) []byte {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("golden file is not JSON: %v", err)
	}
	out, _ := json.Marshal(v)
	return out
}

func Read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Upstream is a fake provider that answers every request with one status and body.
type Upstream struct {
	URL string

	mu      sync.Mutex
	reqs    []*http.Request
	bodies  [][]byte
	status  int
	ctype   string
	body    []byte
	headers http.Header
}

func NewUpstream(t *testing.T, status int, contentType string, body []byte) *Upstream {
	t.Helper()
	u := &Upstream{status: status, ctype: contentType, body: body, headers: http.Header{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.reqs = append(u.reqs, r)
		u.bodies = append(u.bodies, b)
		for k, v := range u.headers {
			w.Header()[k] = v
		}
		u.mu.Unlock()
		w.Header().Set("Content-Type", u.ctype)
		w.WriteHeader(u.status)
		w.Write(u.body)
	}))
	t.Cleanup(srv.Close)
	u.URL = srv.URL
	return u
}

// SetHeader adds a response header, e.g. Retry-After.
func (u *Upstream) SetHeader(k, v string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.headers.Set(k, v)
}

// Last returns the last request and its body.
func (u *Upstream) Last(t *testing.T) (*http.Request, []byte) {
	t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.reqs) == 0 {
		t.Fatal("the provider got no request")
	}
	return u.reqs[len(u.reqs)-1], u.bodies[len(u.bodies)-1]
}

func (u *Upstream) Count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.reqs)
}

// NewHandler starts a fake provider with its own handler and returns its URL.
func NewHandler(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}
