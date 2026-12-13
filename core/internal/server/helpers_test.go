package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/catalog"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/openai"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

const (
	testToken  = "test-gateway-token-0123456789" // the service password
	testAPIKey = "sk-fake-provider-key"
)

type gateway struct {
	url  string
	logs *syncBuffer
	srv  *Server
	db   *store.DB
	keys *testSecrets
}

// newGateway starts fake providers "fake", "fake2", ... (one per handler) and a gateway
// in front of them with the real OpenAI-compatible adapter. "fake" is a cloud provider
// with an API key, the others are local providers without one.
func newGateway(t *testing.T, upstreams ...http.Handler) *gateway {
	t.Helper()
	return newGatewayWith(t, nil, upstreams...)
}

// newGatewayWith lets a test change the dependencies, e.g. lower a limit.
func newGatewayWith(t *testing.T, opt func(*Deps), upstreams ...http.Handler) *gateway {
	t.Helper()
	db := openTestDB(t)
	keys := newTestSecrets()
	for i, h := range upstreams {
		up := httptest.NewServer(h)
		t.Cleanup(up.Close)
		p := store.Provider{Code: "fake", Name: "fake", Kind: provider.KindCloud, BaseURL: up.URL, KeychainRef: "fake"}
		if i > 0 {
			p.Code = fmt.Sprintf("fake%d", i+1)
			p.Name = p.Code
			p.Kind = provider.KindLocal
			p.KeychainRef = ""
		}
		saveProvider(t, db, p)
	}
	keys.Set("fake", testAPIKey)
	return startGateway(t, db, keys, opt)
}

// testCatalog knows three models of "fake": a chat model with a price, a chat model
// that cannot call tools and an embedding model.
const testCatalog = `{"fake":{"models":{
	"m1":{"name":"Model One","limit":{"context":1000,"output":100},"cost":{"input":1.5,"output":2},"tool_call":true},
	"m0":{"name":"Model Zero","tool_call":false},
	"emb":{"name":"Embedder","modalities":{"output":["embedding"]}}}}}`

func startGateway(t *testing.T, db *store.DB, keys *testSecrets, opt func(*Deps)) *gateway {
	t.Helper()
	cat, err := catalog.Parse([]byte(testCatalog))
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	d := Deps{
		DB:           db,
		Secrets:      keys,
		Catalog:      cat,
		Adapter:      openai.New(http.DefaultClient),
		ServiceToken: testToken,
		DataDir:      t.TempDir(),
		Logger:       slog.New(slog.NewTextHandler(logs, nil)),
	}
	if opt != nil {
		opt(&d)
	}
	srv, err := New(context.Background(), d)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	t.Cleanup(srv.Close) // after gw.Close: cleanups run last first
	gw := httptest.NewServer(srv)
	t.Cleanup(gw.Close)
	return &gateway{url: gw.URL, logs: logs, srv: srv, db: db, keys: keys}
}

func openTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "llmhub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func saveProvider(t *testing.T, db *store.DB, p store.Provider) {
	t.Helper()
	if err := db.SaveProvider(context.Background(), p, nil); err != nil {
		t.Fatal(err)
	}
}

// testSecrets is a secrets.Store in memory whose operations can be made to fail,
// as the keychain does when it is locked or the user presses Deny.
type testSecrets struct {
	mem       *secrets.Memory
	mu        sync.Mutex
	getErr    error
	setErr    error
	deleteErr error
}

func newTestSecrets() *testSecrets { return &testSecrets{mem: secrets.NewMemory()} }

func (s *testSecrets) fail(get, set, del error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.getErr, s.setErr, s.deleteErr = get, set, del
}

func (s *testSecrets) errs() (get, set, del error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getErr, s.setErr, s.deleteErr
}

func (s *testSecrets) Set(name, secret string) error {
	if _, err, _ := s.errs(); err != nil {
		return err
	}
	return s.mem.Set(name, secret)
}

func (s *testSecrets) Get(name string) (string, error) {
	if err, _, _ := s.errs(); err != nil {
		return "", err
	}
	return s.mem.Get(name)
}

func (s *testSecrets) Delete(name string) error {
	if _, _, err := s.errs(); err != nil {
		return err
	}
	return s.mem.Delete(name)
}

// sync runs models sync and fails the test if it does not answer 200.
func (g *gateway) sync(t *testing.T, body string) []byte {
	t.Helper()
	resp, data := g.call(t, "POST", "/api/models/sync", body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("models sync: %d %s", resp.StatusCode, data)
	}
	return data
}

// call sends a request with the gateway password and returns the response with its body read.
func (g *gateway) call(t *testing.T, method, path, body string) (*http.Response, []byte) {
	t.Helper()
	return g.callWith(t, method, path, body, map[string]string{"Authorization": "Bearer " + testToken})
}

func (g *gateway) callWith(t *testing.T, method, path, body string, header map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, g.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

type apiError struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code"`
	} `json:"error"`
}

// wantError checks the status and that the body is an OpenAI-style error with the given code.
func wantError(t *testing.T, resp *http.Response, body []byte, status int, code string) apiError {
	t.Helper()
	if resp.StatusCode != status {
		t.Errorf("status = %d, want %d; body %s", resp.StatusCode, status, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var e apiError
	if err := json.Unmarshal(body, &e); err != nil || e.Error.Message == "" {
		t.Fatalf("not an OpenAI error body: %s", body)
	}
	if code != "" && e.Error.Code != code {
		t.Errorf("code = %q, want %q", e.Error.Code, code)
	}
	return e
}

func jsonEqual(t *testing.T, want, got []byte) {
	t.Helper()
	var w, g any
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want is not JSON: %v", err)
	}
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %v\n%s", err, got)
	}
	if !reflect.DeepEqual(w, g) {
		t.Errorf("JSON differs\nwant: %s\n got: %s", want, got)
	}
}

// replyJSON is a fake provider that drains the request and answers with status and body.
func replyJSON(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// waitFor polls until the logs contain s; the log line is written after the response is sent.
func (b *syncBuffer) waitFor(t *testing.T, s string) string {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if out := b.String(); strings.Contains(out, s) {
			return out
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("logs never contained %q:\n%s", s, b.String())
	return ""
}
