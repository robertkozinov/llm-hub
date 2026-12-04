package integrations

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
)

// Supervisor runs the integrations service as a child of serve (decision 2) and
// starts it again when it exits. The command runs through /bin/sh, so the setting may
// carry arguments ("uv run llmhub-integrations"). Its output goes to the serve log.
type Supervisor struct {
	Command string
	Env     []string // added to the environment of serve, e.g. LLMHUB_TOKEN
	Logger  *slog.Logger

	// Zero means the value from package defaults.
	RestartDelay time.Duration
	StopWait     time.Duration
}

// A run shorter than this is a crash at start: the pause before the next one doubles.
const healthyRun = 30 * time.Second

const maxRestartDelay = time.Minute

// Run returns once ctx is done and the service has stopped.
func (s *Supervisor) Run(ctx context.Context) {
	base := cmp.Or(s.RestartDelay, defaults.IntegrationsRestartDelay)
	delay := base
	for {
		start := time.Now()
		err := s.runOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) >= healthyRun {
			delay = base
		}
		s.Logger.Warn("integrations service exited, starting it again", "error", err, "after", delay)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, maxRestartDelay)
	}
}

func (s *Supervisor) runOnce(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", s.Command)
	cmd.Env = append(os.Environ(), s.Env...)
	// Its own process group: the shell's children (python, node of MCP servers) get
	// the signal too, and Ctrl+C in the terminal of serve does not reach them first.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return signalGroup(cmd, syscall.SIGTERM) }
	cmd.WaitDelay = cmp.Or(s.StopWait, defaults.IntegrationsStopWait)
	stdout := &lineLogger{logger: s.Logger, stream: "stdout"}
	stderr := &lineLogger{logger: s.Logger, stream: "stderr"}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	if err := cmd.Start(); err != nil {
		return err
	}
	s.Logger.Info("integrations service started", "pid", cmd.Process.Pid)
	err := cmd.Wait()
	// Whatever is left of the group after the shell is gone.
	signalGroup(cmd, syscall.SIGKILL)
	stdout.flush()
	stderr.flush()
	return err
}

func signalGroup(cmd *exec.Cmd, sig syscall.Signal) error {
	if cmd.Process == nil {
		return nil
	}
	err := syscall.Kill(-cmd.Process.Pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

// lineLogger writes the service's output to the log line by line.
type lineLogger struct {
	logger *slog.Logger
	stream string
	mu     sync.Mutex
	buf    []byte
}

const maxLogLine = 8 << 10

func (l *lineLogger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		l.emit(l.buf[:i])
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > maxLogLine {
		l.emit(l.buf)
		l.buf = nil
	}
	return len(p), nil
}

func (l *lineLogger) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buf) > 0 {
		l.emit(l.buf)
		l.buf = nil
	}
}

func (l *lineLogger) emit(line []byte) {
	line = bytes.TrimRight(line, "\r")
	if len(line) > maxLogLine {
		line = line[:maxLogLine]
	}
	l.logger.Info("integrations", "stream", l.stream, "line", string(line))
}
