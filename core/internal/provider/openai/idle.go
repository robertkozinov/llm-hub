package openai

import (
	"context"
	"fmt"
	"io"
	"time"
)

// If the provider sends no bytes at all for this long, the request is cut.
// ResponseHeaderTimeout covers only the wait before the headers. A var so tests can lower it.
var idleTimeout = 2 * time.Minute

// idleReader cancels the request with a timeout cause when the body goes silent.
// Every byte resets the timer, including SSE comments like ": keep-alive" that sse.Reader drops.
type idleReader struct {
	r     io.Reader
	timer *time.Timer
}

func watchIdle(r io.Reader, cancel context.CancelCauseFunc) *idleReader {
	cause := fmt.Errorf("no data from provider for %s: %w", idleTimeout, context.DeadlineExceeded)
	return &idleReader{r: r, timer: time.AfterFunc(idleTimeout, func() { cancel(cause) })}
}

func (ir *idleReader) Read(p []byte) (int, error) {
	n, err := ir.r.Read(p)
	if n > 0 {
		ir.timer.Reset(idleTimeout)
	}
	return n, err
}

func (ir *idleReader) Stop() { ir.timer.Stop() }
