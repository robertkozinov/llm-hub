package sse

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	w, err := NewWriter(rec, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Data(map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	if err := w.Done(); err != nil {
		t.Fatal(err)
	}
	w.Close()

	if got, want := rec.Body.String(), "data: {\"a\":1}\n\ndata: [DONE]\n\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	for k, want := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-cache"} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if !rec.Flushed {
		t.Error("events were not flushed")
	}

	events, err := readAll(t, rec.Body.String())
	if err != io.EOF || len(events) != 2 || string(events[0].Data) != `{"a":1}` || string(events[1].Data) != "[DONE]" {
		t.Errorf("read back %q, %v", events, err)
	}
}

func TestWriter_HeadersSentAtOnce(t *testing.T) {
	rec := httptest.NewRecorder()
	w, err := NewWriter(rec, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if !rec.Flushed || rec.Code != http.StatusOK {
		t.Errorf("flushed = %v, code = %d: the client must see the stream start before the first chunk", rec.Flushed, rec.Code)
	}
}

func TestWriter_NotFlusher(t *testing.T) {
	if _, err := NewWriter(struct{ http.ResponseWriter }{httptest.NewRecorder()}, 0); err == nil {
		t.Error("want an error for a ResponseWriter without Flush")
	}
}

func TestWriter_KeepAlive(t *testing.T) {
	const interval = 100 * time.Millisecond
	rec := httptest.NewRecorder()
	w, err := NewWriter(rec, interval)
	if err != nil {
		t.Fatal(err)
	}

	// Writes more often than the interval keep the stream busy: no keep-alive between them.
	for range 20 {
		if err := w.Data(1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(interval / 10)
	}
	w.mu.Lock()
	busy := rec.Body.String()
	w.mu.Unlock()
	if strings.Contains(busy, ": keep-alive") {
		t.Errorf("keep-alive sent while data was flowing:\n%q", busy)
	}

	time.Sleep(3 * interval)
	w.Close()
	idle := rec.Body.String()
	if n := strings.Count(idle, ": keep-alive\n\n"); n < 2 {
		t.Errorf("got %d keep-alives after %s of silence, want at least 2:\n%q", n, 3*interval, idle)
	}

	if err := w.Data(1); err == nil {
		t.Error("Data after Close must fail: the handler may have returned already")
	}
	time.Sleep(2 * interval)
	if after := rec.Body.String(); after != idle {
		t.Errorf("wrote after Close:\n%q", strings.TrimPrefix(after, idle))
	}
}
