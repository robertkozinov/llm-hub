// Package reqlog writes the request log (ADR 6) without slowing the gateway down:
// a request only puts its entry into a buffered channel, and one goroutine writes
// the entries to the database in batches.
package reqlog

import (
	"cmp"
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

const maxBatch = 256

type InsertFunc func(context.Context, []store.LogEntry) error

type Writer struct {
	insert  InsertFunc
	logger  *slog.Logger
	ch      chan store.LogEntry
	done    chan struct{}
	dropped atomic.Uint64

	mu     sync.RWMutex // Add holds it for reading, so Close never closes ch under a send
	closed bool
}

// Start runs the writing goroutine. queue is the channel size; zero means the default.
// Close must be called to write what is left and stop it.
func Start(insert InsertFunc, queue int, logger *slog.Logger) *Writer {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	w := &Writer{
		insert: insert,
		logger: logger,
		ch:     make(chan store.LogEntry, cmp.Or(queue, defaults.RequestLogQueue)),
		done:   make(chan struct{}),
	}
	go w.run()
	return w
}

// Add never blocks: when the queue is full, the entry is dropped and counted.
func (w *Writer) Add(e store.LogEntry) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed {
		w.dropped.Add(1) // a request that outlived the shutdown
		return
	}
	select {
	case w.ch <- e:
	default:
		w.dropped.Add(1)
	}
}

// Dropped counts entries lost since the start: the queue was full, the database
// refused a batch, or the request ended after Close.
func (w *Writer) Dropped() uint64 { return w.dropped.Load() }

// Close writes every queued entry and returns when they are in the database.
func (w *Writer) Close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.ch)
	}
	w.mu.Unlock()
	<-w.done
}

func (w *Writer) run() {
	defer close(w.done)
	batch := make([]store.LogEntry, 0, maxBatch)
	for e := range w.ch {
		batch = append(batch[:0], e)
	fill:
		for len(batch) < maxBatch {
			select {
			case e, ok := <-w.ch:
				if !ok {
					break fill
				}
				batch = append(batch, e)
			default:
				break fill
			}
		}
		// Not tied to a request or to serve's context: the queue is written out even on shutdown.
		if err := w.insert(context.Background(), batch); err != nil {
			w.dropped.Add(uint64(len(batch)))
			w.logger.Warn("request log: entries dropped", "count", len(batch), "error", err)
		}
	}
}
