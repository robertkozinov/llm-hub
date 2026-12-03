// Package httpx is the HTTP plumbing shared by the provider adapters: timeouts on
// the headers and on a silent body, size limits, and short error texts.
package httpx

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

const (
	MaxErrorBody = 64 << 10 // read at most this much of an error response
	MaxErrorText = 300      // keep at most this much of a non-JSON error body
)

// TimeoutCause wraps context.DeadlineExceeded so that provider.MapError answers 504.
func TimeoutCause(what string, d time.Duration) error {
	return fmt.Errorf("%s for %s: %w", what, d, context.DeadlineExceeded)
}

// StartFirstByteTimer cancels the request if the headers do not arrive in time.
// Stop it as soon as client.Do returns.
func StartFirstByteTimer(c provider.Conn, cancel context.CancelCauseFunc) *time.Timer {
	d := cmp.Or(c.FirstByteTimeout, defaults.CloudFirstByteTimeout)
	cause := TimeoutCause("no response headers from provider", d)
	return time.AfterFunc(d, func() { cancel(cause) })
}

// IdleReader cancels the request with a timeout cause when the body goes silent.
// Every byte resets the timer, including SSE comments like ": keep-alive" that sse.Reader drops.
type IdleReader struct {
	r       io.Reader
	timeout time.Duration
	timer   *time.Timer
}

func WatchIdle(r io.Reader, c provider.Conn, cancel context.CancelCauseFunc) *IdleReader {
	d := cmp.Or(c.IdleTimeout, defaults.CloudIdleTimeout)
	cause := TimeoutCause("no data from provider", d)
	return &IdleReader{r: r, timeout: d, timer: time.AfterFunc(d, func() { cancel(cause) })}
}

func (ir *IdleReader) Read(p []byte) (int, error) {
	n, err := ir.r.Read(p)
	if n > 0 {
		ir.timer.Reset(ir.timeout)
	}
	return n, err
}

func (ir *IdleReader) Stop() { ir.timer.Stop() }

// Request is one call to a provider. Header holds the provider's auth and version headers.
type Request struct {
	Method  string
	URL     string
	Header  http.Header
	Payload any // encoded as JSON; nil: no body
}

// ReadError turns a non-2xx response into an error; it gets at most MaxErrorBody bytes.
type ReadError func(status int, header http.Header, body []byte) error

// Do sends the request and returns the response only for a 2xx status; any other status
// goes through readErr. cancel must cancel ctx: it cuts the request when the headers are late.
func Do(ctx context.Context, cancel context.CancelCauseFunc, client *http.Client, c provider.Conn, r Request, readErr ReadError) (*http.Response, error) {
	var body io.Reader
	if r.Payload != nil {
		b, err := json.Marshal(r.Payload)
		if err != nil {
			return nil, fmt.Errorf("%s: encode request: %w", c.Code, err)
		}
		body = bytes.NewReader(b)
	}
	httpReq, err := http.NewRequestWithContext(ctx, r.Method, r.URL, body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Code, err)
	}
	for k, v := range r.Header {
		httpReq.Header[k] = v
	}
	if r.Payload != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}

	timer := StartFirstByteTimer(c, cancel)
	resp, err := client.Do(httpReq)
	timer.Stop()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Code, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, MaxErrorBody))
		return nil, readErr(resp.StatusCode, resp.Header, data)
	}
	return resp, nil
}

// Fetch sends a plain request and decodes the JSON response into out.
func Fetch(ctx context.Context, client *http.Client, c provider.Conn, r Request, readErr ReadError, maxBytes int64, out any) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	resp, err := Do(ctx, cancel, client, c, r, readErr)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body := WatchIdle(resp.Body, c, cancel)
	defer body.Stop()
	if err := DecodeBody(body, cmp.Or(maxBytes, defaults.MaxResponseBytes), out); err != nil {
		return fmt.Errorf("%s: %w", c.Code, err) // after an idle cut, net/http reports the cancel cause
	}
	return nil
}

func DecodeBody(r io.Reader, limit int64, v any) error {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return fmt.Errorf("response is larger than %d bytes", limit)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func CutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// FallbackMessage is the message of an error body that is not the provider's JSON.
func FallbackMessage(status int, body []byte) string {
	if s := CutText(strings.TrimSpace(string(body)), MaxErrorText); s != "" {
		return s
	}
	return http.StatusText(status)
}
