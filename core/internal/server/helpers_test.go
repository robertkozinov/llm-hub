package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/openai"
	"github.com/robertkozinov/llm-hub/core/internal/router"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
)

const (
	testToken  = "test-gateway-token-0123456789"
	testAPIKey = "sk-fake-provider-key"
)

type gateway struct {
	url  string
	logs *syncBuffer
}

// newGateway starts fake providers "fake", "fake2", ... (one per handler) and a gateway
// in front of them with the real OpenAI-compatible adapter. "fake" is a cloud provider
// with an API key, the others are local providers without one.
func newGateway(t *testing.T, upstreams ...http.Handler) *gateway {
	t.Helper()
	var entries []router.Entry
	for i, h := range upstreams {
		up := httptest.NewServer(h)
		t.Cleanup(up.Close)
		e := router.Entry{
			Conn: provider.Conn{Code: "fake", BaseURL: up.URL, APIKey: testAPIKey},
			Kind: provider.KindCloud,
		}
		if i > 0 {
			e.Conn.Code = fmt.Sprintf("fake%d", i+1)
			e.Conn.APIKey = ""
			e.Kind = provider.KindLocal
			e.KeyErr = secrets.ErrNotFound
		}
		entries = append(entries, e)
	}
	return startGateway(t, entries)
}

func startGateway(t *testing.T, entries []router.Entry) *gateway {
	t.Helper()
	logs := &syncBuffer{}
	gw := httptest.NewServer(New(Deps{
		GatewayToken: testToken,
		Router:       router.New(entries),
		Adapter:      openai.New(http.DefaultClient),
		Logger:       slog.New(slog.NewTextHandler(logs, nil)),
	}))
	t.Cleanup(gw.Close)
	return &gateway{url: gw.URL, logs: logs}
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
