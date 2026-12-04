package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"syscall"

	"github.com/robertkozinov/llm-hub/core/internal/runfile"
)

var errNotRunning = errors.New("llmhub serve is not running: start it with llmhub serve")

// apiClient talks to a running serve over /api with the service password (ADR 11).
type apiClient struct {
	base  string
	token string
}

func newAPIClient(dataDir string) (*apiClient, error) {
	info, err := runfile.Read(dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errNotRunning
	}
	if err != nil {
		return nil, err
	}
	return &apiClient{base: fmt.Sprintf("http://127.0.0.1:%d", info.Port), token: info.Token}, nil
}

// do sends in as JSON (if not nil) and decodes a 2xx answer into out (if not nil).
// An error answer of serve becomes an error with its message.
func (c *apiClient) do(ctx context.Context, method, path string, in, out any) error {
	resp, err := c.send(ctx, method, path, in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// send is do for a streamed answer: the caller reads and closes the body of a 2xx answer.
func (c *apiClient) send(ctx context.Context, method, path string, in any) (*http.Response, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := http.DefaultClient.Do(req)
	if errors.Is(err, syscall.ECONNREFUSED) {
		return nil, errNotRunning // serve.json left by a killed serve
	}
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return resp, nil
	}
	defer resp.Body.Close()
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.NewDecoder(resp.Body).Decode(&e) == nil && e.Error.Message != "" {
		return nil, errors.New(e.Error.Message)
	}
	return nil, fmt.Errorf("llmhub serve answered %s", resp.Status)
}
