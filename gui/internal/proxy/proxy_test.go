package proxy

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/gui/internal/coreconn"
)

// coreRequest is what the fake core saw.
type coreRequest struct {
	Method, Path, Query, Auth, Body string
}

// fakeCore is llmhub serve on httptest: it records requests and answers with respond.
type fakeCore struct {
	srv  *httptest.Server
	mu   sync.Mutex
	seen []coreRequest
}

func newFakeCore(t *testing.T, respond http.HandlerFunc) *fakeCore {
	t.Helper()
	c := &fakeCore{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.seen = append(c.seen, coreRequest{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), string(body)})
		c.mu.Unlock()
		respond(w, r)
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *fakeCore) port() int { return c.srv.Listener.Addr().(*net.TCPAddr).Port }

func (c *fakeCore) requests() []coreRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]coreRequest(nil), c.seen...)
}

// runfiles hands out serve.json contents in order, the last one forever: a serve restart
// between two reads is a new token in the next one.
type runfiles struct {
	mu    sync.Mutex
	queue []coreconn.Runfile
	reads int
}

func (r *runfiles) read() (coreconn.Runfile, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	rf := r.queue[0]
	if len(r.queue) > 1 {
		r.queue = r.queue[1:]
	}
	return rf, nil
}

func TestProxyAddsToken(t *testing.T) {
	tests := []struct {
		name, method, target, body string
	}{
		{name: "api GET with query", method: http.MethodGet, target: "/api/log?since=24h&limit=5"},
		{name: "v1 POST with body", method: http.MethodPost, target: "/v1/chat/completions", body: `{"model":"openai/gpt-4o"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core := newFakeCore(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				io.WriteString(w, `{"ok":true}`)
			})
			rf := &runfiles{queue: []coreconn.Runfile{{PID: 1, Port: core.port(), Token: "service-token"}}}
			h := New(rf.read)

			req := httptest.NewRequest(tt.method, tt.target, strings.NewReader(tt.body))
			req.Header.Set("Authorization", "Bearer from-the-page")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusCreated || rec.Body.String() != `{"ok":true}` {
				t.Fatalf("client got %d %q", rec.Code, rec.Body.String())
			}
			seen := core.requests()
			if len(seen) != 1 {
				t.Fatalf("core got %d requests, want 1", len(seen))
			}
			path, query, _ := strings.Cut(tt.target, "?")
			want := coreRequest{tt.method, path, query, "Bearer service-token", tt.body}
			if seen[0] != want {
				t.Fatalf("core saw %+v, want %+v", seen[0], want)
			}
		})
	}
}

// Review Focus 4: serve restarted while the GUI is open — the old token gets 401, the proxy
// rereads serve.json and repeats the request once; a second 401 goes to the client as is.
func TestProxyRetriesOnceOn401(t *testing.T) {
	const unauthorized = `{"error":{"message":"invalid api key","type":"invalid_request_error","code":"invalid_api_key"}}`
	tests := []struct {
		name       string
		tokens     []string // serve.json tokens, read in order
		validToken string
		wantStatus int
		wantCalls  int
	}{
		{name: "new token after restart", tokens: []string{"old", "new"}, validToken: "new", wantStatus: http.StatusOK, wantCalls: 2},
		{name: "still rejected after reread", tokens: []string{"old", "older"}, validToken: "new", wantStatus: http.StatusUnauthorized, wantCalls: 2},
		{name: "valid at once", tokens: []string{"new"}, validToken: "new", wantStatus: http.StatusOK, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core := newFakeCore(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+tt.validToken {
					w.WriteHeader(http.StatusUnauthorized)
					io.WriteString(w, unauthorized)
					return
				}
				io.WriteString(w, `{"id":15}`)
			})
			rf := &runfiles{}
			for _, tok := range tt.tokens {
				rf.queue = append(rf.queue, coreconn.Runfile{PID: 1, Port: core.port(), Token: tok})
			}
			h := New(rf.read)

			body := `{"content":"привет"}`
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/conversations/15/messages", strings.NewReader(body)))

			if rec.Code != tt.wantStatus {
				t.Fatalf("client got %d %s, want %d", rec.Code, rec.Body.String(), tt.wantStatus)
			}
			if tt.wantStatus == http.StatusUnauthorized && rec.Body.String() != unauthorized {
				t.Fatalf("client got body %q, want the core's error", rec.Body.String())
			}
			seen := core.requests()
			if len(seen) != tt.wantCalls {
				t.Fatalf("core got %d requests, want %d", len(seen), tt.wantCalls)
			}
			for i, r := range seen {
				if r.Body != body {
					t.Fatalf("request %d reached the core with body %q, want %q", i, r.Body, body)
				}
			}
		})
	}
}

func TestProxyStreamsSSE(t *testing.T) {
	firstRead := make(chan struct{})
	core := newFakeCore(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"type\":\"message.start\",\"message_id\":1}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-firstRead: // the client has the first event while the stream is still open
		case <-time.After(5 * time.Second):
		}
		io.WriteString(w, "data: {\"type\":\"done\"}\n\n")
	})
	rf := &runfiles{queue: []coreconn.Runfile{{PID: 1, Port: core.port(), Token: "t"}}}
	front := httptest.NewServer(New(rf.read))
	t.Cleanup(front.Close)

	resp, err := http.Post(front.URL+"/api/conversations/1/messages", "application/json", strings.NewReader(`{"content":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if sc.Text() != "" {
				lines <- sc.Text()
			}
		}
		close(lines)
	}()

	select {
	case got := <-lines:
		if !strings.Contains(got, "message.start") {
			t.Fatalf("first line %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first event did not arrive before the stream ended: the proxy buffers")
	}
	close(firstRead)
	if got := <-lines; !strings.Contains(got, `"done"`) {
		t.Fatalf("second line %q", got)
	}
}

func TestProxyCoreNotRunning(t *testing.T) {
	closedPort := func() int {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		return ln.Addr().(*net.TCPAddr).Port
	}()
	tests := []struct {
		name    string
		runfile func() (coreconn.Runfile, error)
	}{
		{name: "no serve.json", runfile: func() (coreconn.Runfile, error) { return coreconn.Runfile{}, coreconn.ErrNotRunning }},
		{name: "stale serve.json, port closed", runfile: func() (coreconn.Runfile, error) {
			return coreconn.Runfile{PID: 1, Port: closedPort, Token: "t"}, nil
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			New(tt.runfile).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/providers", nil))

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status %d, want 503", rec.Code)
			}
			var body struct {
				Error struct{ Code, Type, Message string }
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body %q: %v", rec.Body.String(), err)
			}
			if body.Error.Code != "core_not_running" || body.Error.Type != "api_error" || body.Error.Message == "" {
				t.Fatalf("error %+v", body.Error)
			}
		})
	}
}

func TestProxyRejectsHugeBody(t *testing.T) {
	core := newFakeCore(t, func(w http.ResponseWriter, r *http.Request) {})
	rf := &runfiles{queue: []coreconn.Runfile{{PID: 1, Port: core.port(), Token: "t"}}}

	rec := httptest.NewRecorder()
	big := strings.NewReader(strings.Repeat("x", MaxBody+1))
	New(rf.read).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", big))

	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), `"request_too_large"`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if n := len(core.requests()); n != 0 {
		t.Fatalf("core got %d requests", n)
	}
}

// Stopping a chat turn is closing the request: the core must see its request cancelled too.
func TestProxyCancelsCoreRequestWhenClientLeaves(t *testing.T) {
	coreCancelled := make(chan struct{})
	started := make(chan struct{})
	core := newFakeCore(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-r.Context().Done():
			close(coreCancelled)
		case <-time.After(5 * time.Second):
		}
	})
	rf := &runfiles{queue: []coreconn.Runfile{{PID: 1, Port: core.port(), Token: "t"}}}
	front := httptest.NewServer(New(rf.read))
	t.Cleanup(front.Close)

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, front.URL+"/api/conversations/1/messages", strings.NewReader(`{"content":"hi"}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-started
	cancel()

	select {
	case <-coreCancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the core's request was not cancelled after the client left")
	}
}
