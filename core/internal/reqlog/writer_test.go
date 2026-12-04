package reqlog

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/store"
)

type sink struct {
	mu      sync.Mutex
	got     []store.LogEntry
	batches int
	block   chan struct{} // if not nil, insert waits for it
	entered chan struct{} // if not nil, insert signals it on entry
	err     error
}

func (s *sink) insert(_ context.Context, es []store.LogEntry) error {
	if s.entered != nil {
		select {
		case s.entered <- struct{}{}:
		default:
		}
	}
	if s.block != nil {
		<-s.block
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.got = append(s.got, es...)
	s.batches++
	return nil
}

func TestWriter_CloseWritesEverything(t *testing.T) {
	s := &sink{}
	w := Start(s.insert, 1000, nil)
	for i := range 500 {
		w.Add(store.LogEntry{LatencyMS: int64(i)})
	}
	w.Close()
	if len(s.got) != 500 || w.Dropped() != 0 {
		t.Fatalf("written %d, dropped %d, want 500 and 0", len(s.got), w.Dropped())
	}
	for i, e := range s.got {
		if e.LatencyMS != int64(i) {
			t.Fatalf("entry %d has latency %d: order lost", i, e.LatencyMS)
		}
	}
}

func TestWriter_FullQueueDrops(t *testing.T) {
	s := &sink{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	w := Start(s.insert, 2, nil)
	w.Add(store.LogEntry{})
	// An empty queue is not enough: after taking an entry the goroutine still
	// gathers whatever arrives into the same batch. Wait until it is inside insert.
	<-s.entered
	for range 5 {
		w.Add(store.LogEntry{})
	}
	if got := w.Dropped(); got != 3 {
		t.Errorf("dropped = %d, want 3 (queue of 2)", got)
	}
	close(s.block)
	w.Close()
	if len(s.got) != 3 {
		t.Errorf("written %d, want 3", len(s.got))
	}
}

func TestWriter_InsertErrorAndAddAfterClose(t *testing.T) {
	s := &sink{err: errors.New("disk full")}
	w := Start(s.insert, 10, nil)
	w.Add(store.LogEntry{})
	w.Add(store.LogEntry{})
	w.Close()
	w.Add(store.LogEntry{}) // must not panic
	w.Close()               // twice is fine
	if got := w.Dropped(); got != 3 {
		t.Errorf("dropped = %d, want 3", got)
	}
}

func TestWriter_ConcurrentAddAndClose(t *testing.T) {
	s := &sink{}
	w := Start(s.insert, 64, nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				w.Add(store.LogEntry{})
			}
		})
	}
	w.Close()
	wg.Wait()
	if total := uint64(len(s.got)) + w.Dropped(); total != 1600 {
		t.Errorf("written + dropped = %d, want 1600", total)
	}
}
