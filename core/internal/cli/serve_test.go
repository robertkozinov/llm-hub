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
)

const testToken = "test-gateway-token-0123456789"

func writeConfig(t *testing.T, providerURL string, perm os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	data := fmt.Sprintf(`{"gateway_token":%q,"providers":[{"code":"fake","base_url":%q,"api_key":"sk-fake-provider-key"}]}`,
		testToken, providerURL)
	if err := os.WriteFile(path, []byte(data), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil { // WriteFile's perm is masked by umask
		t.Fatal(err)
	}
	return path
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
	addr string
	out  *syncBuffer
	stop context.CancelFunc
	done chan error
}

// start runs runServe in the background and waits until it accepts connections.
func start(t *testing.T, configPath string) *running {
	t.Helper()
	port := freePort(t)
	ctx, cancel := context.WithCancel(t.Context())
	r := &running{addr: fmt.Sprintf("127.0.0.1:%d", port), out: &syncBuffer{}, stop: cancel, done: make(chan error, 1)}
	go func() { r.done <- runServe(ctx, configPath, port, r.out) }()
	t.Cleanup(func() {
		cancel()
		<-r.done
	})

	deadline := time.Now().Add(2 * time.Second)
	for {
		if c, err := net.Dial("tcp", r.addr); err == nil {
			c.Close()
			return r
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

func TestServe_MissingConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nope", "config.json")
	err := runServe(t.Context(), path, freePort(t), io.Discard)
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "config.json") {
		t.Errorf("err = %v, want it to name the missing config file", err)
	}
}

func TestServe_PortBusy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	up := httptest.NewServer(modelsUpstream())
	defer up.Close()
	err = runServe(t.Context(), writeConfig(t, up.URL, 0o600), port, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "in use") || !strings.Contains(err.Error(), fmt.Sprint(port)) {
		t.Errorf("err = %v, want a message that port %d is busy", err, port)
	}
}

func TestServe_StartsAndStops(t *testing.T) {
	up := httptest.NewServer(modelsUpstream())
	defer up.Close()
	r := start(t, writeConfig(t, up.URL, 0o600))

	if !strings.Contains(r.out.String(), r.addr) {
		t.Errorf("output does not show the address %s:\n%s", r.addr, r.out)
	}
	req, _ := http.NewRequest("GET", "http://"+r.addr+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /v1/models = %d, want 200", resp.StatusCode)
	}

	if err := r.waitStopped(t, 6*time.Second); err != nil {
		t.Errorf("runServe = %v, want nil after a normal stop", err)
	}
	if out := r.out.String(); strings.Contains(out, testToken) || strings.Contains(out, "sk-fake-provider-key") {
		t.Errorf("output leaks a secret:\n%s", out)
	}
}

func TestServe_PrintsConfigWarnings(t *testing.T) {
	up := httptest.NewServer(modelsUpstream())
	defer up.Close()
	r := start(t, writeConfig(t, up.URL, 0o644))
	if !strings.Contains(r.out.String(), "chmod 600") {
		t.Errorf("no warning about file permissions:\n%s", r.out)
	}
}

// A request that finishes within the shutdown timeout gets its full answer.
func TestServe_StopLetsShortRequestFinish(t *testing.T) {
	old := shutdownTimeout
	shutdownTimeout = 2 * time.Second
	t.Cleanup(func() { shutdownTimeout = old })

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		time.Sleep(300 * time.Millisecond) // still answering when the stop begins
		io.WriteString(w, `{"id":"c1","object":"chat.completion","created":1,"model":"m1","choices":[]}`)
	}))
	defer up.Close()
	r := start(t, writeConfig(t, up.URL, 0o600))

	type result struct {
		status int
		err    error
	}
	got := make(chan result, 1)
	go func() {
		req, _ := http.NewRequest("POST", "http://"+r.addr+"/v1/chat/completions",
			strings.NewReader(`{"model":"fake/m1","messages":[]}`))
		req.Header.Set("Authorization", "Bearer "+testToken)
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
	old := shutdownTimeout
	shutdownTimeout = 200 * time.Millisecond
	t.Cleanup(func() { shutdownTimeout = old })

	providerCanceled := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done() // the model "thinks" until the gateway gives up
		close(providerCanceled)
	}))
	defer up.Close()
	r := start(t, writeConfig(t, up.URL, 0o600))

	req, _ := http.NewRequest("POST", "http://"+r.addr+"/v1/chat/completions",
		strings.NewReader(`{"model":"fake/m1","stream":true,"messages":[]}`))
	req.Header.Set("Authorization", "Bearer "+testToken)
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
