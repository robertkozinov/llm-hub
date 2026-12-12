package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

func TestClient_CallTool(t *testing.T) {
	var got map[string]any
	var auth string
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.Method != http.MethodPost || r.URL.Path != "/mcp/tools/call" {
			t.Errorf("request %s %s, want POST /mcp/tools/call", r.Method, r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&got)
		io.WriteString(w, `{"content":[{"type":"text","text":"hi"}],"is_error":true}`)
	}))
	defer svc.Close()

	c := &Client{BaseURL: svc.URL, Token: "tok"}
	content, isError, err := c.CallTool(context.Background(), "gh", "search", nil,
		ServerConfig{Transport: "stdio", CommandOrURL: "npx gh"})
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != `[{"type":"text","text":"hi"}]` || !isError {
		t.Errorf("content = %s, is_error = %v", content, isError)
	}
	if auth != "Bearer tok" {
		t.Errorf("Authorization = %q", auth)
	}
	want := map[string]any{"server": "gh", "tool": "search", "arguments": map[string]any{},
		"transport": "stdio", "command_or_url": "npx gh", "env": map[string]any{}}
	gb, _ := json.Marshal(got)
	wb, _ := json.Marshal(want)
	if string(gb) != string(wb) {
		t.Errorf("request = %s, want %s", gb, wb)
	}
}

func TestClient_Errors(t *testing.T) {
	tests := []struct {
		name     string
		handler  http.HandlerFunc
		wantErr  error
		wantCode string
		wantHTTP int
	}{
		{
			name: "service error is kept",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnprocessableEntity)
				io.WriteString(w, `{"error":{"message":"npx failed","type":"invalid_request_error","code":"mcp_connect_failed"}}`)
			},
			wantCode: "mcp_connect_failed",
			wantHTTP: http.StatusUnprocessableEntity,
		},
		{
			name: "plain text error",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				io.WriteString(w, "Traceback ...")
			},
			wantCode: "integrations_error",
			wantHTTP: http.StatusBadGateway,
		},
		{
			name: "slow service times out",
			handler: func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			},
			wantErr: ErrTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := httptest.NewServer(tt.handler)
			defer svc.Close()
			c := &Client{BaseURL: svc.URL, Timeout: 100 * time.Millisecond}
			err := c.RefreshCatalog(context.Background())
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			var apiErr *llm.APIError
			if !errors.As(err, &apiErr) || apiErr.Code != tt.wantCode || apiErr.HTTPStatus != tt.wantHTTP {
				t.Errorf("err = %v, want %d %s", err, tt.wantHTTP, tt.wantCode)
			}
		})
	}
}

func TestClient_Unavailable(t *testing.T) {
	svc := httptest.NewServer(http.NotFoundHandler())
	svc.Close() // nobody listens on the port now
	c := &Client{BaseURL: svc.URL}
	if err := c.Health(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
}

func TestTools_CallTool(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "llmhub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.AddMCPServer(ctx, store.MCPServer{Name: "gh", Transport: "stdio", CommandOrURL: "npx gh"}); err != nil {
		t.Fatal(err)
	}
	keys := secrets.NewMemory()
	if err := SaveEnv(keys, "gh", map[string]string{"GITHUB_TOKEN": "secret"}); err != nil {
		t.Fatal(err)
	}

	var got ServerConfig
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		io.WriteString(w, `{"content":[],"is_error":false}`)
	}))
	defer svc.Close()
	tools := &Tools{DB: db, Secrets: keys, Client: &Client{BaseURL: svc.URL}}

	if _, _, err := tools.CallTool(ctx, "gh", "search", json.RawMessage(`{"q":"x"}`)); err != nil {
		t.Fatal(err)
	}
	if got.CommandOrURL != "npx gh" || got.Env["GITHUB_TOKEN"] != "secret" {
		t.Errorf("service got %+v, want the command and env of gh", got)
	}

	if _, _, err := tools.CallTool(ctx, "nope", "x", nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown server: %v, want ErrNotFound", err)
	}
	if err := db.SetMCPServerEnabled(ctx, "gh", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tools.CallTool(ctx, "gh", "search", nil); !errors.Is(err, ErrServerDisabled) {
		t.Errorf("disabled server: %v, want ErrServerDisabled", err)
	}
}
