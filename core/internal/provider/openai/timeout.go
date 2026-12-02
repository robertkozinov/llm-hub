package openai

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

// timeoutCause wraps context.DeadlineExceeded so that provider.MapError answers 504.
func timeoutCause(what string, d time.Duration) error {
	return fmt.Errorf("%s for %s: %w", what, d, context.DeadlineExceeded)
}

// startFirstByteTimer cancels the request if the headers do not arrive in time.
// Stop it as soon as client.Do returns.
func startFirstByteTimer(c provider.Conn, cancel context.CancelCauseFunc) *time.Timer {
	d := cmp.Or(c.FirstByteTimeout, defaults.CloudFirstByteTimeout)
	cause := timeoutCause("no response headers from provider", d)
	return time.AfterFunc(d, func() { cancel(cause) })
}

// idleReader cancels the request with a timeout cause when the body goes silent.
// Every byte resets the timer, including SSE comments like ": keep-alive" that sse.Reader drops.
type idleReader struct {
	r       io.Reader
	timeout time.Duration
	timer   *time.Timer
}

func watchIdle(r io.Reader, c provider.Conn, cancel context.CancelCauseFunc) *idleReader {
	d := cmp.Or(c.IdleTimeout, defaults.CloudIdleTimeout)
	cause := timeoutCause("no data from provider", d)
	return &idleReader{r: r, timeout: d, timer: time.AfterFunc(d, func() { cancel(cause) })}
}

func (ir *idleReader) Read(p []byte) (int, error) {
	n, err := ir.r.Read(p)
	if n > 0 {
		ir.timer.Reset(ir.timeout)
	}
	return n, err
}

func (ir *idleReader) Stop() { ir.timer.Stop() }
