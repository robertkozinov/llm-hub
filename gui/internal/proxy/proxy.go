// Package proxy forwards the GUI's /api requests to llmhub serve with the service password
// (/v1 is not forwarded: other programs use serve with their own gateway password). The page
// never sees the password, and the core's closed CORS does not matter because the page talks
// to its own origin.
package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"strconv"

	"github.com/robertkozinov/llm-hub/gui/internal/apierr"
	"github.com/robertkozinov/llm-hub/gui/internal/coreconn"
)

// MaxBody is the largest body the core takes (chat messages, api.md section 1).
// Bodies are buffered so a request can be repeated after a 401.
const MaxBody = 32 << 20

// New reads serve.json through runfile on every request: serve may have been restarted
// with a new port or token since the last one.
func New(runfile func() (coreconn.Runfile, error)) http.Handler {
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.Header.Del("Authorization") // the transport sets the service password
			pr.Out.Header.Del("Cookie")
		},
		Transport:     &retryTransport{runfile: runfile, base: &http.Transport{Proxy: nil}},
		FlushInterval: -1, // chat events must reach the page as they come
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(r.Context().Err(), context.Canceled) {
				return // the page closed the request, e.g. stopped a chat turn
			}
			msg := err.Error()
			if !errors.Is(err, coreconn.ErrNotRunning) {
				msg = "llmhub serve does not answer: " + msg
			}
			apierr.Write(w, http.StatusServiceUnavailable, "core_not_running", msg)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, MaxBody+1))
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, "invalid_json", "cannot read the request body")
			return
		}
		if len(body) > MaxBody {
			apierr.Write(w, http.StatusRequestEntityTooLarge, "request_too_large",
				"request body is larger than "+strconv.Itoa(MaxBody)+" bytes")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
		r.ContentLength = int64(len(body))
		rp.ServeHTTP(w, r)
	})
}

// retryTransport points each request at the current serve and, on 401, rereads serve.json
// and repeats the request once (api.md section 1): the token changes on every serve start.
type retryTransport struct {
	runfile func() (coreconn.Runfile, error)
	base    http.RoundTripper
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.send(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	resp.Body.Close()
	return t.send(req)
}

func (t *retryTransport) send(req *http.Request) (*http.Response, error) {
	rf, err := t.runfile()
	if err != nil {
		return nil, err
	}
	out := req.Clone(req.Context())
	out.URL.Host = "127.0.0.1:" + strconv.Itoa(rf.Port)
	out.Host = out.URL.Host
	out.Header.Set("Authorization", "Bearer "+rf.Token)
	// ReverseProxy drops an empty body; a non-nil one would turn a GET into a chunked request.
	if req.Body != nil && req.GetBody != nil {
		if out.Body, err = req.GetBody(); err != nil {
			return nil, err
		}
	}
	return t.base.RoundTrip(out)
}
