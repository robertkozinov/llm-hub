package coreconn

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain lets the test binary play llmhub: the launcher runs it as "<bin> serve --data-dir <dir>",
// so Start and Stop are checked against a real child process, not a stub.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		os.Exit(fakeServe(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// fakeServe behaves like llmhub serve towards its clients: listens, writes serve.json, removes
// it on SIGTERM. A file named "fail" in the data directory makes it exit at once, like a serve
// that cannot start.
func fakeServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "")
	if err := fs.Parse(args); err != nil || *dataDir == "" {
		return 2
	}
	if _, err := os.Stat(filepath.Join(*dataDir, "fail")); err == nil {
		fmt.Fprintln(os.Stderr, "address already in use")
		return 1
	}
	// Every started serve leaves its pid here, so a test can count the processes.
	if f, err := os.OpenFile(filepath.Join(*dataDir, "starts"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, os.Getpid())
		f.Close()
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 1
	}
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/status" || r.Header.Get("Authorization") != "Bearer fake-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, `{"pid":%d,"data_dir":%q}`, os.Getpid(), *dataDir)
	}))
	info, _ := json.Marshal(Runfile{PID: os.Getpid(), Port: ln.Addr().(*net.TCPAddr).Port, Token: "fake-token"})
	if err := os.WriteFile(filepath.Join(*dataDir, "serve.json"), info, 0o600); err != nil {
		return 1
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM)
	<-sig
	os.Remove(filepath.Join(*dataDir, "serve.json"))
	return 0
}

func TestLauncherStartStop(t *testing.T) {
	l := &Launcher{Bin: os.Args[0], DataDir: t.TempDir()}
	t.Cleanup(func() { l.Stop() })

	if l.Running() {
		t.Fatal("Running() before Start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := l.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !l.Running() {
		t.Fatal("Running() = false after Start")
	}
	rf, err := ReadRunfile(l.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if l.Port() != rf.Port {
		t.Fatalf("Port() = %d, serve.json says %d", l.Port(), rf.Port)
	}
	if err := l.Start(ctx); err != nil {
		t.Fatalf("second Start on a running serve: %v", err)
	}
	after, _ := ReadRunfile(l.DataDir)
	if after.PID != rf.PID {
		t.Fatal("second Start launched another serve")
	}

	if err := l.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if l.Running() || l.Port() != 0 {
		t.Fatal("serve still reported running after Stop")
	}
	// The exited child is reaped by the launcher in the background, so give it a moment.
	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(rf.PID, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("serve process %d is still alive", rf.PID)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestLauncherStartFailsWhenServeExits(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fail"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l := &Launcher{Bin: os.Args[0], DataDir: dir}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Now()
	err := l.Start(ctx)

	if err == nil {
		t.Fatal("Start succeeded although serve exited")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("Start waited %v instead of noticing the exit", time.Since(start))
	}
	if !strings.Contains(err.Error(), "address already in use") {
		t.Fatalf("error %q does not carry what serve printed", err)
	}
}

// serve's output goes to <data-dir>/serve.log and stays there: it is the only trace of why
// serve failed later, after Start returned. A log grown past its limit is moved aside once.
func TestLauncherServeLog(t *testing.T) {
	big := strings.Repeat("old line\n", (5<<20)/len("old line\n")+1)
	tests := []struct {
		name        string
		before      string // serve.log of earlier runs; "" — none
		wantLog     string // what serve.log must contain after the failed start
		wantRotated string // what serve.log.1 must hold; "" — it must not exist
	}{
		{name: "no log yet", wantLog: "address already in use\n"},
		{name: "a small log is appended to", before: "earlier run\n", wantLog: "earlier run\naddress already in use\n"},
		{name: "a log over 5 MB is moved to serve.log.1", before: big, wantLog: "address already in use\n", wantRotated: big},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "fail"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			logPath := filepath.Join(dir, "serve.log")
			if tt.before != "" {
				if err := os.WriteFile(logPath, []byte(tt.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			l := &Launcher{Bin: os.Args[0], DataDir: dir}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			err := l.Start(ctx)

			if err == nil {
				t.Fatal("Start succeeded although serve exited")
			}
			// Only this run's output explains this failure.
			if strings.Contains(err.Error(), "earlier run") || strings.Contains(err.Error(), "old line") {
				t.Fatalf("error %q carries output of an earlier run", err)
			}
			data, readErr := os.ReadFile(logPath)
			if readErr != nil {
				t.Fatalf("serve.log: %v", readErr)
			}
			if string(data) != tt.wantLog {
				t.Fatalf("serve.log = %.200q (%d bytes), want %q", data, len(data), tt.wantLog)
			}
			info, _ := os.Stat(logPath)
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Fatalf("serve.log mode %o, want 600", perm)
			}
			rotated, rotErr := os.ReadFile(logPath + ".1")
			if tt.wantRotated == "" {
				if !os.IsNotExist(rotErr) {
					t.Fatalf("serve.log.1 exists: %v", rotErr)
				}
				return
			}
			if string(rotated) != tt.wantRotated {
				t.Fatalf("serve.log.1 holds %d bytes, want the old log of %d", len(rotated), len(tt.wantRotated))
			}
		})
	}
}

func TestLauncherStopWhenNotRunning(t *testing.T) {
	l := &Launcher{Bin: os.Args[0], DataDir: t.TempDir()}
	if err := l.Stop(); err != nil {
		t.Fatalf("Stop on a stopped serve: %v", err)
	}
}

// serve.json whose port is closed or answered by something else is stale: its pid may belong
// to another process by now (here — this test process), so Stop must not signal it.
func TestLauncherIgnoresStaleRunfile(t *testing.T) {
	answering := func(h http.HandlerFunc) func(t *testing.T) int {
		return func(t *testing.T) int {
			srv := httptest.NewServer(h)
			t.Cleanup(srv.Close)
			return srv.Listener.Addr().(*net.TCPAddr).Port
		}
	}
	tests := []struct {
		name string
		port func(t *testing.T) int
	}{
		{name: "port closed", port: func(t *testing.T) int {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ln.Close()
			return ln.Addr().(*net.TCPAddr).Port
		}},
		{name: "port taken by another server", port: answering(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})},
		{name: "another serve with another pid", port: answering(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"pid":1}`)
		})},
		{name: "serve rejects the old token", port: answering(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			stale, _ := json.Marshal(Runfile{PID: os.Getpid(), Port: tt.port(t), Token: "old"})
			if err := os.WriteFile(filepath.Join(dir, "serve.json"), stale, 0o600); err != nil {
				t.Fatal(err)
			}
			l := &Launcher{Bin: os.Args[0], DataDir: dir}

			if l.Running() || l.Port() != 0 {
				t.Fatal("a stale serve.json is reported as running")
			}
			if err := l.Stop(); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			// Reaching this line means the test process was not sent SIGTERM.
		})
	}
}

// The menu asks Running every few seconds for as long as the app lives: the checks must not
// pile up connections or goroutines.
func TestLauncherRunningDoesNotLeak(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"pid":%d}`, os.Getpid())
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	rf, _ := json.Marshal(Runfile{PID: os.Getpid(), Port: srv.Listener.Addr().(*net.TCPAddr).Port, Token: "t"})
	if err := os.WriteFile(filepath.Join(dir, "serve.json"), rf, 0o600); err != nil {
		t.Fatal(err)
	}
	l := &Launcher{Bin: os.Args[0], DataDir: dir}
	if !l.Running() { // warms up the one connection the launcher keeps
		t.Fatal("serve is not reported running")
	}
	before := runtime.NumGoroutine()

	for range 100 {
		if !l.Running() {
			t.Fatal("serve is not reported running")
		}
	}

	if grown := runtime.NumGoroutine() - before; grown > 5 {
		t.Fatalf("100 checks left %d more goroutines", grown)
	}
}

// A serve.json of a dead process is stale without asking its port: the port may be taken by
// anything by now, and a check over HTTP costs up to a second.
func TestLauncherDeadPidIsNotAsked(t *testing.T) {
	asked := make(chan struct{}, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		fmt.Fprintf(w, `{"pid":%d}`, os.Getpid())
	}))
	t.Cleanup(srv.Close)
	dead := exec.Command("/usr/bin/true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	rf, _ := json.Marshal(Runfile{PID: dead.Process.Pid, Port: srv.Listener.Addr().(*net.TCPAddr).Port, Token: "t"})
	if err := os.WriteFile(filepath.Join(dir, "serve.json"), rf, 0o600); err != nil {
		t.Fatal(err)
	}
	l := &Launcher{Bin: os.Args[0], DataDir: dir}

	if l.Running() {
		t.Fatal("a dead serve is reported running")
	}
	if len(asked) != 0 {
		t.Fatal("the port of a dead serve was asked")
	}
}

// The window's switch and the menu may start serve at the same moment.
func TestLauncherConcurrentStartRunsOneServe(t *testing.T) {
	l := &Launcher{Bin: os.Args[0], DataDir: t.TempDir()}
	t.Cleanup(func() { l.Stop() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- l.Start(ctx) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("Start: %v", err)
		}
	}

	starts, _ := os.ReadFile(filepath.Join(l.DataDir, "starts"))
	if n := strings.Count(string(starts), "\n"); n != 1 {
		t.Fatalf("%d serve processes started, want 1", n)
	}
}

func TestFindLLMHub(t *testing.T) {
	notFound := func(string) (string, error) { return "", errors.New("not in PATH") }
	inPath := func(string) (string, error) { return "/usr/local/bin/llmhub", nil }
	tests := []struct {
		name     string
		besideMe string // file mode of llmhub next to the app binary; "" — no file
		lookPath func(string) (string, error)
		want     string // "beside" — the file next to the app binary
		wantErr  bool
	}{
		{name: "next to the app binary wins over PATH", besideMe: "exec", lookPath: inPath, want: "beside"},
		{name: "not executable next to the binary falls back to PATH", besideMe: "plain", lookPath: inPath, want: "/usr/local/bin/llmhub"},
		{name: "only in PATH", lookPath: inPath, want: "/usr/local/bin/llmhub"},
		{name: "nowhere", lookPath: notFound, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exeDir := t.TempDir()
			beside := filepath.Join(exeDir, "llmhub")
			switch tt.besideMe {
			case "exec":
				writeFile(t, beside, 0o755)
			case "plain":
				writeFile(t, beside, 0o644)
			}

			got, err := FindLLMHub(exeDir, tt.lookPath)

			if tt.wantErr {
				if !errors.Is(err, ErrLLMHubNotFound) {
					t.Fatalf("err = %v, want ErrLLMHubNotFound", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := tt.want
			if want == "beside" {
				want = beside
			}
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func writeFile(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
}
