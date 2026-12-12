package coreconn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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

	// switching makes Start and Stop one at a time: the window's switch and the menu's may be
	// pressed together, and two Starts would both see serve not running and launch two.
	switching sync.Mutex

	clientOnce sync.Once
	client     *http.Client
}

// statusClient is one for the launcher's life: the menu checks serve every few seconds, and a
// client per check would leave its idle connection and goroutines behind each time.
func (l *Launcher) statusClient() *http.Client {
	l.clientOnce.Do(func() {
		l.client = &http.Client{
			Timeout: statusTimeout,
			Transport: &http.Transport{
				Proxy:               nil,
				MaxIdleConnsPerHost: 1,
				IdleConnTimeout:     30 * time.Second,
			},
		}
	})
	return l.client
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
	// A dead pid settles it without the network. A live one may be another process that got
	// the pid since, so it still goes on to the check below.
	if rf.PID <= 0 || syscall.Kill(rf.PID, 0) != nil {
		return Runfile{}, false
	}
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(rf.Port)+"/api/status", nil)
	if err != nil {
		return Runfile{}, false
	}
	req.Header.Set("Authorization", "Bearer "+rf.Token)
	resp, err := l.statusClient().Do(req)
	if err != nil {
		return Runfile{}, false
	}
	defer func() {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10)) // lets the connection be reused
		resp.Body.Close()
	}()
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
	l.switching.Lock()
	defer l.switching.Unlock()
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
	// Output goes to a file, not a pipe: after the app quits a pipe would break and the next
	// write would kill serve with SIGPIPE. The file stays: it is the only trace of why serve
	// stopped later.
	logFile, offset, err := openServeLog(l.DataDir)
	if err != nil {
		return fmt.Errorf("start llmhub serve: %w", err)
	}
	defer logFile.Close()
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
			return fmt.Errorf("llmhub serve exited: %v%s", err, tail(logFile.Name(), offset))
		case <-ctx.Done():
			return fmt.Errorf("llmhub serve did not answer: %w%s", ctx.Err(), tail(logFile.Name(), offset))
		case <-tick.C:
		}
	}
}

// Stop sends SIGTERM to the pid of serve.json and waits until serve is gone. A serve.json that
// no live serve confirms is stale, and its pid may belong to another process by now, so it
// gets no signal.
func (l *Launcher) Stop() error {
	l.switching.Lock()
	defer l.switching.Unlock()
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

// ServeLog is where serve's stdout and stderr go; one older copy is kept next to it.
const ServeLog = "serve.log"

const maxServeLog = 5 << 20

// openServeLog opens <data-dir>/serve.log for appending, moving a log over maxServeLog to
// serve.log.1 first. offset is where this run's output starts.
func openServeLog(dataDir string) (*os.File, int64, error) {
	name := filepath.Join(dataDir, ServeLog)
	if info, err := os.Stat(name); err == nil && info.Size() > maxServeLog {
		if err := os.Rename(name, name+".1"); err != nil {
			return nil, 0, err
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, 0, err
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, info.Size(), nil
}

// tail is the end of what serve printed since offset, prefixed for an error message; "" when
// there is none. Earlier runs' output in the same log explains other failures.
func tail(name string, offset int64) string {
	f, err := os.Open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(f)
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
