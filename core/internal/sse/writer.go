package sse

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Writer is safe for concurrent use: keep-alives are written from a timer goroutine.
type Writer struct {
	mu        sync.Mutex
	w         http.ResponseWriter
	f         http.Flusher
	keepAlive time.Duration
	timer     *time.Timer // nil without keep-alive
	closed    bool
}

// NewWriter sends the stream headers right away. If keepAlive > 0, a ": keep-alive"
// comment is written whenever nothing was written for that long: clients and proxies
// drop connections that stay silent while a model thinks.
// Close must be called before the handler returns.
func NewWriter(w http.ResponseWriter, keepAlive time.Duration) (*Writer, error) {
	f, ok := w.(http.Flusher)
	if !ok {
		return nil, errors.New("sse: ResponseWriter does not support flushing")
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	f.Flush()

	sw := &Writer{w: w, f: f, keepAlive: keepAlive}
	if keepAlive > 0 {
		sw.mu.Lock() // the timer may fire before the field is set
		sw.timer = time.AfterFunc(keepAlive, sw.sendKeepAlive)
		sw.mu.Unlock()
	}
	return sw, nil
}

func (w *Writer) Data(v any) error {
	b, err := json.Marshal(v) // never contains raw newlines, so one "data:" line is enough
	if err != nil {
		return err
	}
	return w.write("data: " + string(b) + "\n\n")
}

func (w *Writer) Done() error {
	return w.write("data: [DONE]\n\n")
}

// Close stops keep-alives. After it returns, the Writer never touches the ResponseWriter.
func (w *Writer) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.timer != nil {
		w.timer.Stop()
	}
}

func (w *Writer) sendKeepAlive() {
	w.write(": keep-alive\n\n")
}

func (w *Writer) write(s string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return errors.New("sse: write after Close")
	}
	if _, err := w.w.Write([]byte(s)); err != nil {
		return err
	}
	w.f.Flush()
	if w.timer != nil {
		w.timer.Reset(w.keepAlive)
	}
	return nil
}
