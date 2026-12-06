package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/integrations"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// fakeService is the integrations service on :4100: it records the calls it gets
// and answers connect with tools.
type fakeService struct {
	*httptest.Server
	mu    sync.Mutex
	calls []string // "METHOD path", path escaped as sent
	auth  []string
	tools string // the tools array connect answers with
	last  map[string]json.RawMessage
}

func newFakeService(t *testing.T) *fakeService {
	t.Helper()
	f := &fakeService{tools: `[{"name":"search","description":"Search code","input_schema":{"type":"object"}}]`}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.calls = append(f.calls, r.Method+" "+r.URL.EscapedPath())
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		f.last = body
		tools := f.tools
		f.mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/connect"):
			io.WriteString(w, `{"tools":`+tools+`}`)
		case r.URL.Path == "/local/search":
			io.WriteString(w, `{"data":[{"hf_repo":"org/m","quantizations":["Q4_K_M"],"size_bytes":10,"downloads":5}]}`)
		case r.URL.Path == "/mcp/tools/call":
			io.WriteString(w, `{"content":[],"is_error":false}`)
		case r.Method == http.MethodDelete || strings.HasSuffix(r.URL.Path, "/stop"):
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeService) called(call string) bool { return f.count(call) > 0 }

func (f *fakeService) count(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (f *fakeService) lastBody() map[string]json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

// newIntegrationsGateway has the built-in providers (ollama for local models) and the
// fake service; svc nil: no service is configured.
func newIntegrationsGateway(t *testing.T, svc *fakeService) *gateway {
	t.Helper()
	db := openTestDB(t)
	if err := db.SyncBuiltin(context.Background(), provider.Builtin); err != nil {
		t.Fatal(err)
	}
	return startGateway(t, db, newTestSecrets(), func(d *Deps) {
		if svc != nil {
			d.Integrations = &integrations.Client{BaseURL: svc.URL, Token: testToken}
		}
	})
}

func (g *gateway) mustCall(t *testing.T, method, path, body string, want int) []byte {
	t.Helper()
	resp, data := g.call(t, method, path, body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: %d %s, want %d", method, path, resp.StatusCode, data, want)
	}
	return data
}

func (g *gateway) mcpServer(t *testing.T, name string) mcpServerView {
	t.Helper()
	var list struct {
		Data []mcpServerView `json:"data"`
	}
	json.Unmarshal(g.mustCall(t, "GET", "/api/mcp/servers", "", http.StatusOK), &list)
	for _, s := range list.Data {
		if s.Name == name {
			return s
		}
	}
	return mcpServerView{}
}

// eventually waits for background work, such as connecting a server.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMCPServer_Lifecycle(t *testing.T) {
	svc := newFakeService(t)
	g := newIntegrationsGateway(t, svc)

	body := g.mustCall(t, "POST", "/api/mcp/servers",
		`{"name":"gh","transport":"stdio","command_or_url":"npx -y gh-mcp","env":{"GITHUB_TOKEN":"ghp_secret"}}`, http.StatusCreated)
	jsonEqual(t, []byte(`{"name":"gh","catalog_entry":null,"transport":"stdio","command_or_url":"npx -y gh-mcp",
		"enabled":true,"status":"stopped","last_error":null,"tools":0}`), body)

	eventually(t, "the server to connect", func() bool { return g.mcpServer(t, "gh").Status == store.MCPRunning })
	if got := string(svc.lastBody()["env"]); got != `{"GITHUB_TOKEN":"ghp_secret"}` {
		t.Errorf("connect env = %s, want the env from the keychain", got)
	}
	if env, _ := g.keys.Get(integrations.EnvSecret("gh")); !strings.Contains(env, "ghp_secret") {
		t.Errorf("keychain mcp:gh = %q, want the env", env)
	}
	if g.mcpServer(t, "gh").Tools != 1 {
		t.Errorf("tools = %d, want 1", g.mcpServer(t, "gh").Tools)
	}
	jsonEqual(t, []byte(`{"data":[{"name":"search","description":"Search code","input_schema":{"type":"object"},"permission":"ask"}]}`),
		g.mustCall(t, "GET", "/api/mcp/servers/gh/tools", "", http.StatusOK))

	// Switching off stops the server on the service.
	g.mustCall(t, "PATCH", "/api/mcp/servers/gh", `{"enabled":false}`, http.StatusOK)
	eventually(t, "the server to stop", func() bool { return svc.called("POST /mcp/servers/gh/stop") })

	g.mustCall(t, "DELETE", "/api/mcp/servers/gh", "", http.StatusNoContent)
	if _, err := g.keys.Get(integrations.EnvSecret("gh")); err == nil {
		t.Error("the env of a removed server is still in the keychain")
	}
	resp, data := g.call(t, "DELETE", "/api/mcp/servers/gh", "")
	wantError(t, resp, data, http.StatusNotFound, "mcp_server_not_found")
}

func TestAddMCPServer_Errors(t *testing.T) {
	g := newIntegrationsGateway(t, newFakeService(t))
	g.mustCall(t, "PUT", "/internal/mcp/catalog",
		`{"entries":[{"registry_name":"io.github/norun","package_type":"npm"}]}`, http.StatusNoContent)
	g.mustCall(t, "POST", "/api/mcp/servers", `{"name":"gh","transport":"stdio","command_or_url":"x"}`, http.StatusCreated)

	tests := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"name taken", `{"name":"gh","transport":"stdio","command_or_url":"x"}`, http.StatusConflict, "mcp_server_name_taken"},
		{"underscore in name", `{"name":"my_srv","transport":"stdio","command_or_url":"x"}`, http.StatusBadRequest, "invalid_parameter"},
		{"bad transport", `{"name":"a","transport":"sse","command_or_url":"x"}`, http.StatusBadRequest, "invalid_parameter"},
		{"empty command", `{"name":"a","transport":"stdio"}`, http.StatusBadRequest, "invalid_parameter"},
		{"http without URL", `{"name":"a","transport":"http","command_or_url":"npx x"}`, http.StatusBadRequest, "invalid_parameter"},
		{"catalog and command", `{"name":"a","catalog_entry":"io.github/norun","transport":"stdio","command_or_url":"x"}`, http.StatusBadRequest, "invalid_parameter"},
		{"unknown catalog entry", `{"name":"a","catalog_entry":"io.github/none"}`, http.StatusBadRequest, "invalid_parameter"},
		{"catalog entry without run config", `{"name":"a","catalog_entry":"io.github/norun"}`, http.StatusBadRequest, "invalid_parameter"},
		{"unknown field", `{"name":"a","transport":"stdio","command_or_url":"x","nope":1}`, http.StatusBadRequest, "invalid_json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := g.call(t, "POST", "/api/mcp/servers", tt.body)
			wantError(t, resp, body, tt.status, tt.code)
		})
	}
}

func TestAddMCPServer_FromCatalog(t *testing.T) {
	g := newIntegrationsGateway(t, newFakeService(t))
	g.mustCall(t, "PUT", "/internal/mcp/catalog", `{"entries":[
		{"registry_name":"io.github/fs","version":"1.0","description":"Files","package_type":"npm",
		 "run_config":{"transport":"stdio","command_or_url":"npx -y fs-mcp","extra":1},"is_recommended":true},
		{"registry_name":"io.github/web","package_type":"remote","run_config":null}]}`, http.StatusNoContent)

	jsonEqual(t, []byte(`{"data":[{"registry_name":"io.github/fs","version":"1.0","description":"Files","package_type":"npm","is_recommended":true}]}`),
		g.mustCall(t, "GET", "/api/mcp/catalog?recommended=true", "", http.StatusOK))
	jsonEqual(t, []byte(`{"data":[{"registry_name":"io.github/web","version":"","description":"","package_type":"remote","is_recommended":false}]}`),
		g.mustCall(t, "GET", "/api/mcp/catalog?query=WEB", "", http.StatusOK))

	g.mustCall(t, "POST", "/api/mcp/servers", `{"name":"fs","catalog_entry":"io.github/fs"}`, http.StatusCreated)
	s := g.mcpServer(t, "fs")
	if s.CatalogEntry == nil || *s.CatalogEntry != "io.github/fs" || s.CommandOrURL != "npx -y fs-mcp" {
		t.Errorf("server = %+v, want the command from the catalog entry", s)
	}
}

// Without the service, routes that need it answer 503; the rest work from the database.
func TestIntegrationsUnavailable(t *testing.T) {
	down := newFakeService(t)
	down.Close()
	gateways := map[string]*gateway{
		"not configured": newIntegrationsGateway(t, nil),
		"not running":    newIntegrationsGateway(t, down),
	}
	for gname, g := range gateways {
		g.mustCall(t, "POST", "/api/mcp/servers", `{"name":"gh","transport":"stdio","command_or_url":"x"}`, http.StatusCreated)
		eventually(t, "the failed connect", func() bool { return g.mcpServer(t, "gh").Status == store.MCPError })
		if le := g.mcpServer(t, "gh").LastError; le == nil || !strings.Contains(*le, "not running") {
			t.Errorf("%s: last_error = %v, want that the service is not running", gname, le)
		}
		tests := []struct{ method, path, body string }{
			{"POST", "/api/mcp/catalog/refresh", ""},
			{"POST", "/api/mcp/servers/gh/sync", ""},
			{"GET", "/api/local-models/search?query=llama", ""},
			{"POST", "/api/local-models", `{"hf_repo":"org/m"}`},
		}
		for _, tt := range tests {
			t.Run(gname+" "+tt.method+" "+tt.path, func(t *testing.T) {
				resp, body := g.call(t, tt.method, tt.path, tt.body)
				wantError(t, resp, body, http.StatusServiceUnavailable, "integrations_unavailable")
			})
		}
		g.mustCall(t, "GET", "/api/mcp/servers", "", http.StatusOK)
		g.mustCall(t, "GET", "/api/local-models", "", http.StatusOK)
	}
}

// Rule 6 through the routes of the service.
func TestPutMCPTools_KeepsPermissions(t *testing.T) {
	g := newIntegrationsGateway(t, nil)
	g.mustCall(t, "POST", "/api/mcp/servers", `{"name":"gh","transport":"stdio","command_or_url":"x"}`, http.StatusCreated)
	g.mustCall(t, "PUT", "/internal/mcp/servers/gh/tools", `{"tools":[{"name":"a"},{"name":"b"}]}`, http.StatusNoContent)
	g.mustCall(t, "PATCH", "/api/mcp/servers/gh/tools/a", `{"permission":"allow"}`, http.StatusOK)
	g.mustCall(t, "PUT", "/internal/mcp/servers/gh/tools", `{"tools":[{"name":"a","description":"new"},{"name":"c"}]}`, http.StatusNoContent)

	jsonEqual(t, []byte(`{"data":[
		{"name":"a","description":"new","input_schema":null,"permission":"allow"},
		{"name":"c","description":"","input_schema":null,"permission":"ask"}]}`),
		g.mustCall(t, "GET", "/api/mcp/servers/gh/tools", "", http.StatusOK))
}

func TestPatchMCPTool_Errors(t *testing.T) {
	g := newIntegrationsGateway(t, nil)
	g.mustCall(t, "POST", "/api/mcp/servers", `{"name":"gh","transport":"stdio","command_or_url":"x"}`, http.StatusCreated)
	g.mustCall(t, "PUT", "/internal/mcp/servers/gh/tools", `{"tools":[{"name":"a"}]}`, http.StatusNoContent)
	tests := []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"bad permission", "/api/mcp/servers/gh/tools/a", `{"permission":"always"}`, http.StatusBadRequest, "invalid_permission"},
		{"unknown tool", "/api/mcp/servers/gh/tools/zz", `{"permission":"deny"}`, http.StatusNotFound, "mcp_tool_not_found"},
		{"unknown server", "/api/mcp/servers/zz/tools/a", `{"permission":"deny"}`, http.StatusNotFound, "mcp_server_not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := g.call(t, "PATCH", tt.path, tt.body)
			wantError(t, resp, body, tt.status, tt.code)
		})
	}
}

func TestInternalRoutes_Errors(t *testing.T) {
	g := newIntegrationsGateway(t, nil)
	g.mustCall(t, "POST", "/api/mcp/servers", `{"name":"gh","transport":"stdio","command_or_url":"x"}`, http.StatusCreated)
	// Without a service the connect fails at once; wait for it so it does not overwrite the status below.
	eventually(t, "the failed connect", func() bool { return g.mcpServer(t, "gh").Status == store.MCPError })
	tests := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"tools of unknown server", "PUT", "/internal/mcp/servers/zz/tools", `{"tools":[]}`, http.StatusNotFound, "mcp_server_not_found"},
		{"status of unknown server", "PATCH", "/internal/mcp/servers/zz", `{"status":"running"}`, http.StatusNotFound, "mcp_server_not_found"},
		{"bad status", "PATCH", "/internal/mcp/servers/gh", `{"status":"up"}`, http.StatusBadRequest, "invalid_parameter"},
		{"bad package type", "PUT", "/internal/mcp/catalog", `{"entries":[{"registry_name":"x","package_type":"cargo"}]}`, http.StatusBadRequest, "invalid_parameter"},
		{"bad local status", "POST", "/internal/local-models/status", `{"hf_repo":"o/m","ollama_name":"m","status":"done"}`, http.StatusBadRequest, "invalid_parameter"},
		{"no ollama name", "POST", "/internal/local-models/status", `{"hf_repo":"o/m","status":"ready"}`, http.StatusBadRequest, "invalid_parameter"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := g.call(t, tt.method, tt.path, tt.body)
			wantError(t, resp, body, tt.status, tt.code)
		})
	}

	g.mustCall(t, "PATCH", "/internal/mcp/servers/gh", `{"status":"error","last_error":"npx: not found"}`, http.StatusNoContent)
	if le := g.mcpServer(t, "gh").LastError; le == nil || *le != "npx: not found" {
		t.Errorf("last_error = %v", le)
	}

	// A gateway password opens /v1 only.
	tc := g.addToken(t, "cursor")
	if got := g.callAs(t, tc.Token, "PUT", "/internal/mcp/catalog"); got != http.StatusForbidden {
		t.Errorf("gateway password on /internal: %d, want 403", got)
	}
}

// A server whose tools chats have called is hidden, not deleted, and its name is free again.
func TestRemoveMCPServer_HiddenWithHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "llmhub.db")
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.SyncBuiltin(context.Background(), provider.Builtin); err != nil {
		t.Fatal(err)
	}
	g := startGateway(t, db, newTestSecrets(), nil)
	g.mustCall(t, "POST", "/api/mcp/servers", `{"name":"gh","transport":"stdio","command_or_url":"x"}`, http.StatusCreated)
	g.mustCall(t, "PUT", "/internal/mcp/servers/gh/tools", `{"tools":[{"name":"a"}]}`, http.StatusNoContent)
	// Chats are another block's tables: write the history by hand.
	// busy_timeout: the gateway may be writing the server's status in the background.
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for _, q := range []string{
		`INSERT INTO model (id, provider_id, model_name) SELECT 1000, id, 'm' FROM provider WHERE code = 'ollama'`,
		`INSERT INTO conversation (id, model_id, created_at) VALUES (1, 1000, 0)`,
		`INSERT INTO message (id, conversation_id, role, created_at) VALUES (1, 1, 'assistant', 0)`,
		`INSERT INTO tool_call (message_id, tool_id, status) SELECT 1, id, 'ok' FROM mcp_tool`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	g.mustCall(t, "DELETE", "/api/mcp/servers/gh", "", http.StatusNoContent)
	if s := g.mcpServer(t, "gh"); s.Name != "" {
		t.Errorf("hidden server is listed: %+v", s)
	}
	resp, body := g.call(t, "GET", "/api/mcp/servers/gh/tools", "")
	wantError(t, resp, body, http.StatusNotFound, "mcp_server_not_found")
	g.mustCall(t, "POST", "/api/mcp/servers", `{"name":"gh","transport":"stdio","command_or_url":"y"}`, http.StatusCreated)
}

func TestLocalModels(t *testing.T) {
	svc := newFakeService(t)
	g := newIntegrationsGateway(t, svc)

	jsonEqual(t, []byte(`{"data":[{"hf_repo":"org/m","quantizations":["Q4_K_M"],"size_bytes":10,"downloads":5}]}`),
		g.mustCall(t, "GET", "/api/local-models/search?query=m", "", http.StatusOK))

	// The model is there at once, before the service reports anything.
	downloading := `{"id":1,"hf_repo":"org/m","quantization":"Q4_K_M","model":"ollama/hf.co/org/m:Q4_K_M",
		"status":"downloading","progress":null,"size_bytes":null,"error":null}`
	jsonEqual(t, []byte(downloading),
		g.mustCall(t, "POST", "/api/local-models", `{"hf_repo":"org/m","quantization":"Q4_K_M"}`, http.StatusAccepted))
	pull := svc.lastBody()
	if string(pull["hf_repo"]) != `"org/m"` || string(pull["ollama_name"]) != `"hf.co/org/m:Q4_K_M"` {
		t.Errorf("pull body = %s %s, want the repository and its Ollama name", pull["hf_repo"], pull["ollama_name"])
	}
	jsonEqual(t, []byte(`{"data":[`+downloading+`]}`), g.mustCall(t, "GET", "/api/local-models", "", http.StatusOK))

	// The same model again: no second download.
	pulls := svc.count("POST /local/models/pull")
	jsonEqual(t, []byte(downloading),
		g.mustCall(t, "POST", "/api/local-models", `{"hf_repo":"org/m","quantization":"Q4_K_M"}`, http.StatusOK))
	if got := svc.count("POST /local/models/pull"); got != pulls {
		t.Errorf("pulls = %d, want %d: the model is downloading already", got, pulls)
	}

	g.mustCall(t, "POST", "/internal/local-models/status",
		`{"hf_repo":"org/m","quantization":"Q4_K_M","ollama_name":"hf.co/org/m:Q4_K_M","status":"error","error":"disk full"}`,
		http.StatusNoContent)
	// A model in error is pulled again.
	jsonEqual(t, []byte(downloading),
		g.mustCall(t, "POST", "/api/local-models", `{"hf_repo":"org/m","quantization":"Q4_K_M"}`, http.StatusAccepted))
	if got := svc.count("POST /local/models/pull"); got != pulls+1 {
		t.Errorf("pulls = %d, want %d: a failed model is pulled again", got, pulls+1)
	}

	g.mustCall(t, "POST", "/internal/local-models/status",
		`{"hf_repo":"org/m","quantization":"Q4_K_M","ollama_name":"hf.co/org/m:Q4_K_M","status":"downloading","progress":0.25,"size_bytes":10}`,
		http.StatusNoContent)
	jsonEqual(t, []byte(`{"data":[{"id":1,"hf_repo":"org/m","quantization":"Q4_K_M","model":"ollama/hf.co/org/m:Q4_K_M",
		"status":"downloading","progress":0.25,"size_bytes":10,"error":null}]}`),
		g.mustCall(t, "GET", "/api/local-models", "", http.StatusOK))

	g.mustCall(t, "DELETE", "/api/local-models/1", "", http.StatusNoContent)
	if !svc.called("DELETE /local/models/hf.co%2Forg%2Fm:Q4_K_M") {
		t.Errorf("service calls %v, want the model deleted by its escaped Ollama name", svc.calls)
	}
	for _, path := range []string{"/api/local-models/1", "/api/local-models/abc"} {
		resp, body := g.call(t, "DELETE", path, "")
		wantError(t, resp, body, http.StatusNotFound, "local_model_not_found")
	}

	// The download finishes after the user deleted it: the report must not bring it back.
	resp, body := g.call(t, "POST", "/internal/local-models/status",
		`{"hf_repo":"org/m","quantization":"Q4_K_M","ollama_name":"hf.co/org/m:Q4_K_M","status":"ready","progress":1}`)
	wantError(t, resp, body, http.StatusNotFound, "local_model_not_found")
	jsonEqual(t, []byte(`{"data":[]}`), g.mustCall(t, "GET", "/api/local-models", "", http.StatusOK))
}

func TestPullLocalModel_Errors(t *testing.T) {
	tests := []struct {
		name, body string
		status     int
		code       string
	}{
		{"no slash", `{"hf_repo":"nope"}`, http.StatusBadRequest, "invalid_parameter"},
		{"empty owner", `{"hf_repo":"/m"}`, http.StatusBadRequest, "invalid_parameter"},
	}
	g := newIntegrationsGateway(t, newFakeService(t))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := g.call(t, "POST", "/api/local-models", tt.body)
			wantError(t, resp, body, tt.status, tt.code)
		})
	}
}

// Without the service the model is still recorded, in error, so a later POST retries it.
func TestPullLocalModel_ServiceDown(t *testing.T) {
	g := newIntegrationsGateway(t, nil)
	resp, body := g.call(t, "POST", "/api/local-models", `{"hf_repo":"org/m"}`)
	wantError(t, resp, body, http.StatusServiceUnavailable, "integrations_unavailable")
	var list struct {
		Data []localModelView `json:"data"`
	}
	json.Unmarshal(g.mustCall(t, "GET", "/api/local-models", "", http.StatusOK), &list)
	if len(list.Data) != 1 || list.Data[0].Status != store.LocalError || list.Data[0].Model != "ollama/hf.co/org/m" ||
		list.Data[0].Error == nil || !strings.Contains(*list.Data[0].Error, "not running") {
		t.Errorf("local models = %+v, want org/m in error, named hf.co/org/m", list.Data)
	}
}

func TestToolCaller_UsesServiceToken(t *testing.T) {
	svc := newFakeService(t)
	g := newIntegrationsGateway(t, svc)
	g.mustCall(t, "POST", "/api/mcp/servers", `{"name":"gh","transport":"stdio","command_or_url":"x"}`, http.StatusCreated)
	tools := &integrations.Tools{DB: g.db, Secrets: g.keys, Client: g.srv.Integrations}
	if _, _, err := tools.CallTool(context.Background(), "gh", "search", nil); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	for _, a := range svc.auth {
		if a != "Bearer "+testToken {
			t.Errorf("Authorization = %q, want the service password", a)
		}
	}
}
