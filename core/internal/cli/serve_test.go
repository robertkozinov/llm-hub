package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/runfile"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

const testAPIKey = "sk-fake-provider-key"

// newDataDir is a data directory whose database has a cloud provider "fake" at
// providerURL; its key is in the returned store.
func newDataDir(t *testing.T, providerURL string) (string, secrets.Store) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	db, err := store.Open(context.Background(), filepath.Join(dir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := store.Provider{Code: "fake", Name: "fake", Kind: provider.KindCloud, BaseURL: providerURL, KeychainRef: "fake"}
	if err := db.SaveProvider(context.Background(), p, nil); err != nil {
		t.Fatal(err)
	}
	keys := secrets.NewMemory()
	keys.Set("fake", testAPIKey)
	return dir, keys
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

type running struct {
	addr  string
	token string // the service password from serve.json
	out   *syncBuffer
	stop  context.CancelFunc
	done  chan error
}

// start runs runServe in the background and waits until it has written serve.json
// and accepts connections.
func start(t *testing.T, opts serveOptions) *running {
	t.Helper()
	if opts.Port == 0 {
		opts.Port = freePort(t)
	}
	ctx, cancel := context.WithCancel(t.Context())
	r := &running{addr: fmt.Sprintf("127.0.0.1:%d", opts.Port), out: &syncBuffer{}, stop: cancel, done: make(chan error, 1)}
	go func() { r.done <- runServe(ctx, opts, r.out) }()
	t.Cleanup(func() {
		cancel()
		<-r.done
	})

	deadline := time.Now().Add(5 * time.Second)
	for {
		if info, err := runfile.Read(opts.DataDir); err == nil && info.Port == opts.Port {
			if c, err := net.Dial("tcp", r.addr); err == nil {
				c.Close()
				r.token = info.Token
				return r
			}
		}
		select {
		case err := <-r.done:
			t.Fatalf("serve exited early: %v\n%s", err, r.out)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("serve did not start:\n%s", r.out)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (r *running) get(t *testing.T, path string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", "http://"+r.addr+path, nil)
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// waitStopped cancels the server and returns runServe's result.
func (r *running) waitStopped(t *testing.T, within time.Duration) error {
	t.Helper()
	r.stop()
	select {
	case err := <-r.done:
		r.done <- err // for the cleanup
		return err
	case <-time.After(within):
		t.Fatalf("serve did not stop within %s", within)
		return nil
	}
}

func modelsUpstream() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, `{"object":"list","data":[{"id":"m1","object":"model","created":1,"owned_by":"x"}]}`)
	}
}

func TestServe_PortBusy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	dir, keys := newDataDir(t, "http://127.0.0.1:1")
	err = runServe(t.Context(), serveOptions{DataDir: dir, Port: port, Secrets: keys}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "in use") || !strings.Contains(err.Error(), fmt.Sprint(port)) {
		t.Errorf("err = %v, want a message that port %d is busy", err, port)
	}
	if _, err := runfile.Read(dir); err == nil {
		t.Error("serve.json written although serve did not start")
	}
}

func TestServe_StartsAndStops(t *testing.T) {
	up := httptest.NewServer(modelsUpstream())
	defer up.Close()
	dir, keys := newDataDir(t, up.URL)
	r := start(t, serveOptions{DataDir: dir, Secrets: keys})

	if !strings.Contains(r.out.String(), r.addr) {
		t.Errorf("output does not show the address %s:\n%s", r.addr, r.out)
	}
	if resp := r.get(t, "/v1/models"); resp.StatusCode != http.StatusOK {
		t.Errorf("GET /v1/models = %d, want 200", resp.StatusCode)
	}
	info, err := os.Stat(filepath.Join(dir, runfile.Name))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("serve.json: %v, %v; want mode 600", info, err)
	}

	if err := r.waitStopped(t, 6*time.Second); err != nil {
		t.Errorf("runServe = %v, want nil after a normal stop", err)
	}
	if _, err := runfile.Read(dir); err == nil {
		t.Error("serve.json is still there after the stop")
	}
	if out := r.out.String(); strings.Contains(out, r.token) || strings.Contains(out, testAPIKey) {
		t.Errorf("output leaks a secret:\n%s", out)
	}
}

// After kill -9 serve.json stays behind; the next serve must start anyway.
func TestServe_StaleRunFile(t *testing.T) {
	dir, keys := newDataDir(t, "http://127.0.0.1:1")
	if err := runfile.Write(dir, runfile.Info{PID: 1, Port: freePort(t), Token: "old"}); err != nil {
		t.Fatal(err)
	}
	r := start(t, serveOptions{DataDir: dir, Secrets: keys})
	if r.token == "old" {
		t.Error("serve.json was not replaced")
	}
}

func TestServe_AlreadyRunning(t *testing.T) {
	dir, keys := newDataDir(t, "http://127.0.0.1:1")
	first := start(t, serveOptions{DataDir: dir, Secrets: keys})

	err := runServe(t.Context(), serveOptions{DataDir: dir, Port: freePort(t), Secrets: keys}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "already running") || !strings.Contains(err.Error(), first.addr[len("127.0.0.1:"):]) {
		t.Errorf("err = %v, want already running on the first port", err)
	}
	if info, _ := runfile.Read(dir); info.Token != first.token {
		t.Error("the second serve replaced serve.json of the first one")
	}
}

// The default directory is ours and is closed; a directory given with --data-dir
// may be the user's own folder and is left as it is.
func TestServe_DataDirModes(t *testing.T) {
	tests := []struct {
		name    string
		own     bool
		mode    os.FileMode // 0: the directory does not exist
		wantDir os.FileMode
	}{
		{"default directory is closed", true, 0o755, 0o700},
		{"default directory is created closed", true, 0, 0o700},
		{"--data-dir is left as it is", false, 0o755, 0o755},
		{"--data-dir is created closed", false, 0, 0o700},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			if tt.mode != 0 {
				if err := os.Mkdir(dir, tt.mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dir, tt.mode); err != nil { // Mkdir's mode is masked by umask
					t.Fatal(err)
				}
			}
			start(t, serveOptions{DataDir: dir, OwnDataDir: tt.own, Secrets: secrets.NewMemory()})
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != tt.wantDir {
				t.Errorf("mode %o, want %o", got, tt.wantDir)
			}
		})
	}
}

func TestServe_Hints(t *testing.T) {
	dir, keys := newDataDir(t, "http://127.0.0.1:1")
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := start(t, serveOptions{DataDir: dir, Secrets: keys})
	out := r.out.String()
	for _, want := range []string{"config.json is no longer used", "llmhub keys add", "llmhub tokens add"} {
		if !strings.Contains(out, want) {
			t.Errorf("output has no %q:\n%s", want, out)
		}
	}
}

func TestServe_ShutdownTimeoutSetting(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		time.Sleep(300 * time.Millisecond) // still answering when the stop begins
		io.WriteString(w, `{"id":"c1","object":"chat.completion","created":1,"model":"m1","choices":[]}`)
	}))
	defer up.Close()
	dir, keys := newDataDir(t, up.URL)
	db, err := store.Open(context.Background(), filepath.Join(dir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(context.Background(), store.SettingShutdownTimeout, "7s"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	r := start(t, serveOptions{DataDir: dir, Secrets: keys})
	done := make(chan struct{})
	go func() {
		defer close(done)
		req, _ := http.NewRequest("POST", "http://"+r.addr+"/v1/chat/completions",
			strings.NewReader(`{"model":"fake/m1","messages":[]}`))
		req.Header.Set("Authorization", "Bearer "+r.token)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	time.Sleep(100 * time.Millisecond) // let the request reach the provider
	r.waitStopped(t, 3*time.Second)
	<-done
	if !strings.Contains(r.out.String(), "up to 7s for 1 unfinished requests") {
		t.Errorf("the setting was not used:\n%s", r.out)
	}
}

// With nothing running, stopping says so and does not promise a wait.
func TestServe_StopWhenIdle(t *testing.T) {
	dir, keys := newDataDir(t, "http://127.0.0.1:1")
	r := start(t, serveOptions{DataDir: dir, Secrets: keys})
	r.waitStopped(t, 3*time.Second)
	out := r.out.String()
	if !strings.Contains(out, "Stopping") || strings.Contains(out, "waiting up to") {
		t.Errorf("idle stop output:\n%s", out)
	}
}

// A request that finishes within the shutdown timeout gets its full answer.
func TestServe_StopLetsShortRequestFinish(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		time.Sleep(300 * time.Millisecond) // still answering when the stop begins
		io.WriteString(w, `{"id":"c1","object":"chat.completion","created":1,"model":"m1","choices":[]}`)
	}))
	defer up.Close()
	dir, keys := newDataDir(t, up.URL)
	r := start(t, serveOptions{DataDir: dir, Secrets: keys, ShutdownTimeout: 2 * time.Second})

	type result struct {
		status int
		err    error
	}
	got := make(chan result, 1)
	go func() {
		req, _ := http.NewRequest("POST", "http://"+r.addr+"/v1/chat/completions",
			strings.NewReader(`{"model":"fake/m1","messages":[]}`))
		req.Header.Set("Authorization", "Bearer "+r.token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			got <- result{err: err}
			return
		}
		resp.Body.Close()
		got <- result{status: resp.StatusCode}
	}()
	time.Sleep(100 * time.Millisecond) // let the request reach the provider

	if err := r.waitStopped(t, 3*time.Second); err != nil {
		t.Errorf("runServe = %v, want nil", err)
	}
	if res := <-got; res.err != nil || res.status != http.StatusOK {
		t.Errorf("request during stop: status %d, err %v; want 200", res.status, res.err)
	}
}

// A stream that outlives the shutdown timeout is cut, and so is its provider request.
func TestServe_OpenStreamDoesNotBlockStop(t *testing.T) {
	providerCanceled := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done() // the model "thinks" until the gateway gives up
		close(providerCanceled)
	}))
	defer up.Close()
	dir, keys := newDataDir(t, up.URL)
	r := start(t, serveOptions{DataDir: dir, Secrets: keys, ShutdownTimeout: 200 * time.Millisecond})

	req, _ := http.NewRequest("POST", "http://"+r.addr+"/v1/chat/completions",
		strings.NewReader(`{"model":"fake/m1","stream":true,"messages":[]}`))
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if err := r.waitStopped(t, 2*time.Second); err != nil {
		t.Errorf("runServe = %v, want nil", err)
	}
	select {
	case <-providerCanceled:
	case <-time.After(time.Second):
		t.Error("provider request was not canceled after the forced stop")
	}
	rest, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(rest), `"code":"gateway_shutting_down"`) || strings.Contains(string(rest), "[DONE]") {
		t.Errorf("client got %q, want a gateway_shutting_down error event and no [DONE]", rest)
	}

	// The log entry of the stopped stream is in the database once serve has returned.
	db, err := store.Open(context.Background(), filepath.Join(dir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	entries, err := db.Log(context.Background(), store.LogQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ErrorCode != "gateway_shutting_down" {
		t.Errorf("log = %+v, want one gateway_shutting_down entry", entries)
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

// serve starts the integrations service from the setting, tells it where the core is,
// and stops it on exit.
func TestServe_StartsIntegrations(t *testing.T) {
	dir, keys := newDataDir(t, "http://127.0.0.1:1")
	marker := filepath.Join(t.TempDir(), "service.txt")
	db, err := store.Open(context.Background(), filepath.Join(dir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	command := `echo "$LLMHUB_URL $LLMHUB_TOKEN" > '` + marker + `'; echo ready; sleep 60`
	if err := db.SetSetting(context.Background(), store.SettingIntegrationsCommand, command); err != nil {
		t.Fatal(err)
	}
	db.Close()

	r := start(t, serveOptions{DataDir: dir, Secrets: keys})
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(r.out.String(), "line=ready") {
		if time.Now().After(deadline) {
			t.Fatalf("the service did not start:\n%s", r.out)
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if want := "http://" + r.addr + " " + r.token + "\n"; string(got) != want {
		t.Errorf("service env = %q, want %q", got, want)
	}
	if err := r.waitStopped(t, 6*time.Second); err != nil {
		t.Errorf("runServe = %v", err)
	}
}

// Statuses left by the last run describe processes that are gone: the integrations
// service starts with nothing connected.
func TestServe_ResetsMCPStatuses(t *testing.T) {
	up := httptest.NewServer(modelsUpstream())
	t.Cleanup(up.Close)
	dir, keys := newDataDir(t, up.URL)
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(dir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	for name, status := range map[string]string{"fs": store.MCPRunning, "gh": store.MCPError} {
		if err := db.AddMCPServer(ctx, store.MCPServer{Name: name, Transport: "stdio", CommandOrURL: "npx " + name}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetMCPServerStatus(ctx, name, status, "old failure"); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	start(t, serveOptions{DataDir: dir, Secrets: keys})
	out, err := llmhub(t, dir, "", "mcp", "servers")
	if err != nil || strings.Contains(out, "running") || strings.Contains(out, "error") ||
		strings.Contains(out, "old failure") || strings.Count(out, "stopped") != 2 {
		t.Errorf("mcp servers after start: %v\n%s", err, out)
	}
}
