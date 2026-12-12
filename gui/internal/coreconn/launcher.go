package coreconn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var ErrLLMHubNotFound = errors.New("llmhub is not found next to the app or in PATH")

const (
	defaultStartTimeout = 15 * time.Second
	// serve waits up to serve.shutdown_timeout (5s by default) for open requests.
	defaultStopTimeout = 10 * time.Second
	pollInterval       = 50 * time.Millisecond
	statusTimeout      = time.Second
	stderrTail         = 4 << 10 // of serve's output, kept for the error when it does not start
)

// Launcher starts and stops llmhub serve of one data directory, whoever started it (ADR 1):
// the GUI starts serve if it is not running and never stops it on exit.
type Launcher struct {
	Bin          string // path to llmhub; "" when it is not installed
	DataDir      string
	StartTimeout time.Duration // 0 — defaultStartTimeout
	StopTimeout  time.Duration // 0 — defaultStopTimeout
}

// FindLLMHub prefers llmhub next to the app binary, then PATH.
func FindLLMHub(exeDir string, lookPath func(string) (string, error)) (string, error) {
	beside := filepath.Join(exeDir, "llmhub")
	if info, err := os.Stat(beside); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
		return beside, nil
	}
	if p, err := lookPath("llmhub"); err == nil {
		return p, nil
	}
	return "", ErrLLMHubNotFound
}

func (l *Launcher) Found() bool { return l.Bin != "" }

// Running is true only when serve.json belongs to a serve that answers (see live).
func (l *Launcher) Running() bool {
	_, ok := l.live()
	return ok
}

// Port of the running serve; 0 when it is not running.
func (l *Launcher) Port() int {
	rf, ok := l.live()
	if !ok {
		return 0
	}
	return rf.Port
}

// live checks that serve.json belongs to a running serve: its port answers /api/status with
// its token and the same pid. An open port alone may be any program that took it since.
func (l *Launcher) live() (Runfile, bool) {
	rf, err := ReadRunfile(l.DataDir)
	if err != nil {
		return Runfile{}, false
	}
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(rf.Port)+"/api/status", nil)
	if err != nil {
		return Runfile{}, false
	}
	req.Header.Set("Authorization", "Bearer "+rf.Token)
	client := http.Client{Timeout: statusTimeout, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		return Runfile{}, false
	}
	defer resp.Body.Close()
	var status struct {
		PID int `json:"pid"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&status) != nil || status.PID != rf.PID {
		return Runfile{}, false
	}
	return rf, true
}

// Start runs serve in its own session, so it outlives the app, and waits until it answers.
// A running serve is left as is.
func (l *Launcher) Start(ctx context.Context) error {
	if l.Running() {
		return nil
	}
	if !l.Found() {
		return ErrLLMHubNotFound
	}
	args := []string{"serve"}
	// The default directory is passed by omission: with --data-dir serve treats it as someone
	// else's folder and does not fix its permissions.
	if l.DataDir != DefaultDataDir() {
		args = append(args, "--data-dir", l.DataDir)
	}
	// stderr goes to a file, not a pipe: after the app quits a pipe would break and the next
	// write would kill serve with SIGPIPE. The file is unlinked once Start is done.
	logFile, err := os.CreateTemp("", "llmhub-serve-*.log")
	if err != nil {
		return fmt.Errorf("start llmhub serve: %w", err)
	}
	defer func() {
		logFile.Close()
		os.Remove(logFile.Name())
	}()
	cmd := exec.Command(l.Bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start llmhub serve: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }() // reaps the child whenever it exits

	ctx, cancel := context.WithTimeout(ctx, orDefault(l.StartTimeout, defaultStartTimeout))
	defer cancel()
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	for {
		if l.Running() {
			return nil
		}
		select {
		case err := <-exited:
			return fmt.Errorf("llmhub serve exited: %v%s", err, tail(logFile.Name()))
		case <-ctx.Done():
			return fmt.Errorf("llmhub serve did not answer: %w%s", ctx.Err(), tail(logFile.Name()))
		case <-tick.C:
		}
	}
}

// Stop sends SIGTERM to the pid of serve.json and waits until serve is gone. A serve.json that
// no live serve confirms is stale, and its pid may belong to another process by now, so it
// gets no signal.
func (l *Launcher) Stop() error {
	rf, ok := l.live()
	if !ok {
		return nil
	}
	if err := syscall.Kill(rf.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("stop llmhub serve: %w", err)
	}
	deadline := time.Now().Add(orDefault(l.StopTimeout, defaultStopTimeout))
	for time.Now().Before(deadline) {
		if !l.Running() {
			return nil
		}
		time.Sleep(pollInterval)
	}
	return fmt.Errorf("llmhub serve (pid %d) did not stop in time", rf.PID)
}

// tail is the end of serve's output, prefixed for an error message; "" when there is none.
func tail(name string) string {
	data, err := os.ReadFile(name)
	if err != nil {
		return ""
	}
	if len(data) > stderrTail {
		data = data[len(data)-stderrTail:]
	}
	out := strings.TrimSpace(string(data))
	if out == "" {
		return ""
	}
	return ": " + out
}

func orDefault(d, def time.Duration) time.Duration {
	if d == 0 {
		return def
	}
	return d
}
