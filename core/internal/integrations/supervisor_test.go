package integrations

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestSupervisor_RestartsAndLogs(t *testing.T) {
	logs := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Supervisor{
		Command:      `echo "hello $LLMHUB_TEST"; echo oops >&2; exit 3`,
		Env:          []string{"LLMHUB_TEST=world"},
		Logger:       slog.New(slog.NewTextHandler(logs, nil)),
		RestartDelay: 10 * time.Millisecond,
	}
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for strings.Count(logs.String(), `line="hello world"`) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("the service was not started twice; log:\n%s", logs)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if !strings.Contains(logs.String(), `stream=stderr line=oops`) {
		t.Errorf("stderr is not in the log:\n%s", logs)
	}
}

// Stopping serve stops the service and what it started, without waiting for them.
func TestSupervisor_StopsTheGroup(t *testing.T) {
	logs := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Supervisor{
		Command:  `sleep 60 & echo started; wait`,
		Logger:   slog.New(slog.NewTextHandler(logs, nil)),
		StopWait: time.Second,
	}
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logs.String(), "line=started") {
		if time.Now().After(deadline) {
			t.Fatalf("the service did not start; log:\n%s", logs)
		}
		time.Sleep(10 * time.Millisecond)
	}
	start := time.Now()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("stopping took %s, want the group to end on SIGTERM", d)
	}
}
