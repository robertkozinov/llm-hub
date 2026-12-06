package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/runfile"
)

// fakeServe stands in for a running serve: commands find it by serve.json in dir,
// and every request it gets is recorded.
type fakeServe struct {
	dir  string
	mux  *http.ServeMux
	mu   sync.Mutex
	reqs []string // "METHOD /path?query body"
}

func newFakeServe(t *testing.T) *fakeServe {
	t.Helper()
	f := &fakeServe{dir: t.TempDir(), mux: http.NewServeMux()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.mu.Lock()
		f.reqs = append(f.reqs, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		f.mu.Unlock()
		f.mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	if err := runfile.Write(f.dir, runfile.Info{PID: 1, Port: port, Token: "test-token"}); err != nil {
		t.Fatal(err)
	}
	return f
}

// answer makes the route answer with status and body.
func (f *fakeServe) answer(pattern string, status int, body string) {
	f.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	})
}

func (f *fakeServe) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reqs...)
}

// requested reports whether a request starts with prefix, like `PATCH /api/x {"a":1}`.
func (f *fakeServe) requested(prefix string) bool {
	for _, r := range f.requests() {
		if strings.HasPrefix(r, prefix) {
			return true
		}
	}
	return false
}

// llmhubSplit is llmhub with stdout and stderr apart.
func llmhubSplit(t *testing.T, dataDir, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := NewRootCmd()
	var out, errOut bytes.Buffer
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(append([]string{"--data-dir", dataDir}, args...))
	err = cmd.ExecuteContext(t.Context())
	return out.String(), errOut.String(), err
}
