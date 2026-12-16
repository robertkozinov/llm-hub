package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/sse"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// scriptedUpstream is a fake streaming provider: the n-th request gets the n-th reply,
// the last reply repeats. It keeps the request bodies. After failWith every request
// gets that error instead.
type scriptedUpstream struct {
	mu        sync.Mutex
	replies   [][]string
	bodies    []map[string]any
	errStatus int
	errBody   string
}

func (u *scriptedUpstream) failWith(status int, body string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.errStatus, u.errBody = status, body
}

func (u *scriptedUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	u.mu.Lock()
	u.bodies = append(u.bodies, body)
	reply := u.replies[min(len(u.bodies), len(u.replies))-1]
	status, errBody := u.errStatus, u.errBody
	u.mu.Unlock()
	if status != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, errBody)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range reply {
		io.WriteString(w, "data: "+e+"\n\n")
	}
	io.WriteString(w, "data: [DONE]\n\n")
}

func (u *scriptedUpstream) requests() []map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]map[string]any(nil), u.bodies...)
}

func textReply(parts ...string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, chunk(0, p))
	}
	return append(out,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		usageChunk)
}

func toolReply(callID, name, args string) []string {
	return []string{fmt.Sprintf(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,`+
		`"delta":{"role":"assistant","tool_calls":[{"index":0,"id":%q,"type":"function","function":{"name":%q,"arguments":%q}}]},`+
		`"finish_reason":"tool_calls"}]}`, callID, name, args)}
}

// fakeTools is the ToolCaller of the tests; block makes a call wait for its context.
type fakeTools struct {
	mu    sync.Mutex
	calls []string // "server/tool args"
	block bool
}

func (f *fakeTools) CallTool(ctx context.Context, server, tool string, args json.RawMessage) (json.RawMessage, bool, error) {
	f.mu.Lock()
	f.calls = append(f.calls, server+"/"+tool+" "+string(args))
	block := f.block
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, false, ctx.Err()
	}
	return json.RawMessage(`[{"type":"text","text":"result"}]`), false, nil
}

func (f *fakeTools) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type agentEnv struct {
	gw    *gateway
	up    *scriptedUpstream
	tools *fakeTools
	raw   *sql.DB // the same database file, for setup and checks the API does not offer
}

// newAgentEnv starts a gateway with the scripted provider "fake" and one MCP tool
// srv/echo with the given permission. Model fake/m1 can call tools by the test catalog.
func newAgentEnv(t *testing.T, permission string, opt func(*Deps), replies ...[]string) *agentEnv {
	t.Helper()
	return newAgentEnvWith(t, permission, opt, false, replies...)
}

// newAgentEnvWith with ollama adds the built-in providers, ollama answering from the
// same script.
func newAgentEnvWith(t *testing.T, permission string, opt func(*Deps), ollama bool, replies ...[]string) *agentEnv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "llmhub.db")
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })

	env := &agentEnv{up: &scriptedUpstream{replies: replies}, tools: &fakeTools{}, raw: raw}
	upSrv := httptest.NewServer(env.up)
	t.Cleanup(upSrv.Close)
	saveProvider(t, db, store.Provider{Code: "fake", Name: "fake", Kind: provider.KindCloud, BaseURL: upSrv.URL, KeychainRef: "fake"})
	if ollama {
		if err := db.SyncBuiltin(context.Background(), provider.Builtin); err != nil {
			t.Fatal(err)
		}
		p, _ := db.Provider(context.Background(), "ollama")
		p.BaseURL = upSrv.URL + "/v1"
		saveProvider(t, db, p)
	}
	keys := newTestSecrets()
	keys.Set("fake", testAPIKey)
	env.exec(t, `INSERT INTO mcp_server (id, name, transport, command_or_url) VALUES (1, 'srv', 'stdio', 'srv-cmd')`)
	env.exec(t, `INSERT INTO mcp_tool (id, server_id, name, input_schema, permission)
		VALUES (1, 1, 'echo', '{"type":"object","properties":{"x":{"type":"number"}}}', ?)`, permission)
	env.gw = startGateway(t, db, keys, func(d *Deps) {
		d.Tools = env.tools
		if opt != nil {
			opt(d)
		}
	})
	return env
}

func (e *agentEnv) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := e.raw.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// queryString reads one value; no row reads as "".
func (e *agentEnv) queryString(t *testing.T, query string, args ...any) string {
	t.Helper()
	var s sql.NullString
	err := e.raw.QueryRow(query, args...).Scan(&s)
	if err != nil && err != sql.ErrNoRows {
		t.Fatalf("%s: %v", query, err)
	}
	return s.String
}

func (e *agentEnv) newConversation(t *testing.T, body string) int64 {
	t.Helper()
	var c conversationJSON
	e.gw.callJSON(t, "POST", "/api/conversations", body, http.StatusCreated, &c)
	return c.ID
}

type event map[string]any

func (ev event) str(k string) string { s, _ := ev[k].(string); return s }

// post sends a message and reads the stream to its end; onEvent runs for every event
// as it arrives. A cancelled ctx ends the reading without failing the test.
func (e *agentEnv) post(t *testing.T, ctx context.Context, conv int64, body string, onEvent func(event)) []event {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("%s/api/conversations/%d/messages", e.gw.url, conv), strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d: %s", resp.StatusCode, data)
	}
	var out []event
	r := sse.NewReader(resp.Body, 0)
	for {
		raw, err := r.Next()
		if err == io.EOF || (err != nil && ctx.Err() != nil) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		var ev event
		if err := json.Unmarshal(raw.Data, &ev); err != nil {
			t.Fatalf("event %s: %v", raw.Data, err)
		}
		out = append(out, ev)
		if onEvent != nil {
			onEvent(ev)
		}
	}
}

func types(events []event) string {
	var ts []string
	for _, ev := range events {
		s := ev.str("type")
		if s == "tool_result" {
			s += ":" + ev.str("status")
		}
		if s == "error" {
			e, _ := ev["error"].(map[string]any)
			s += ":" + fmt.Sprint(e["code"])
		}
		ts = append(ts, s)
	}
	return strings.Join(ts, " ")
}

func wantTypes(t *testing.T, events []event, want string) {
	t.Helper()
	if got := types(events); got != want {
		t.Errorf("events = %s\nwant     %s", got, want)
	}
}

// waitUntil polls fn: some effects of a turn land after the stream has ended.
func waitUntil(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The skill goes first; every message is saved and the request is in the log with
// the conversation.
func TestAgent_TextTurn(t *testing.T) {
	env := newAgentEnv(t, "allow", nil, textReply("hel", "lo"))
	var sk skillView
	env.gw.callJSON(t, "POST", "/api/skills", `{"name":"terse","prompt":"Be terse."}`, http.StatusCreated, &sk)
	conv := env.newConversation(t, fmt.Sprintf(`{"model":"fake/m0","skill_id":%d}`, sk.ID))

	events := env.post(t, context.Background(), conv, `{"content":"hi"}`, nil)
	wantTypes(t, events, "message.start delta delta message.end done")
	if events[1].str("content") != "hel" || events[3].str("finish_reason") != "stop" || events[3]["usage"] == nil {
		t.Errorf("events = %v", events)
	}
	if events[0]["message_id"] != events[3]["message_id"] {
		t.Errorf("message.start and message.end name different messages: %v", events)
	}

	reqs := env.up.requests()
	if len(reqs) != 1 {
		t.Fatalf("provider got %d requests", len(reqs))
	}
	msgs, _ := json.Marshal(reqs[0]["messages"])
	jsonEqual(t, []byte(`[{"role":"system","content":"Be terse."},{"role":"user","content":"hi"}]`), msgs)

	var c conversationJSON
	env.gw.callJSON(t, "GET", fmt.Sprintf("/api/conversations/%d", conv), "", http.StatusOK, &c)
	if len(c.Messages) != 2 {
		t.Fatalf("saved %d messages, want 2", len(c.Messages))
	}
	jsonEqual(t, []byte(`{"role":"assistant","content":"hello"}`), c.Messages[1].Message)

	waitUntil(t, "the request log entry", func() bool {
		return env.queryString(t, `SELECT count(*) FROM request_log WHERE conversation_id = ? AND client = 'llmhub'
			AND provider = 'fake' AND model = 'm0' AND prompt_tokens = 5`, conv) == "1"
	})
}

// Tools go to a model unless the gateway knows it cannot call them: from the model
// list in the database (the catalog or Ollama's /api/show), else from the catalog.
// A model nobody describes gets them, and the provider decides (ADR 17).
func TestAgent_ToolsByModel(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		name      string
		model     string
		listed    *store.Model // in the provider's model list, as models sync saves it
		wantTools bool
	}{
		{"catalog says it can", "fake/m1", nil, true},
		{"catalog says it cannot", "fake/m0", nil, false},
		{"nobody knows the model", "fake/m2", nil, true},
		{"list says no, catalog says yes", "fake/m1", &store.Model{Name: "m1", Kind: "chat", ToolCall: &no}, false},
		{"listed with null, catalog says no", "fake/m0", &store.Model{Name: "m0", Kind: "chat"}, false},
		{"ollama says it can", "ollama/llama3.2", &store.Model{Name: "llama3.2", Kind: "chat", ToolCall: &yes}, true},
		{"ollama says it cannot", "ollama/llama3.2", &store.Model{Name: "llama3.2", Kind: "chat", ToolCall: &no}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newAgentEnvWith(t, "allow", nil, true, textReply("ok"))
			if tt.listed != nil {
				code, _, _ := strings.Cut(tt.model, "/")
				if err := env.gw.db.SyncModels(context.Background(), code, []store.Model{*tt.listed}); err != nil {
					t.Fatal(err)
				}
			}
			conv := env.newConversation(t, fmt.Sprintf(`{"model":%q}`, tt.model))

			wantTypes(t, env.post(t, context.Background(), conv, `{"content":"hi"}`, nil), "message.start delta message.end done")
			reqs := env.up.requests()
			if len(reqs) != 1 {
				t.Fatalf("provider got %d requests", len(reqs))
			}
			if _, got := reqs[0]["tools"]; got != tt.wantTools {
				t.Errorf("tools sent = %v, want %v", got, tt.wantTools)
			}
		})
	}
}

// A provider that refuses tools ends the turn with its own error; the gateway does not
// ask again without them (ADR 17).
func TestAgent_ProviderRejectsTools(t *testing.T) {
	env := newAgentEnv(t, "allow", nil, textReply("never"))
	env.up.failWith(http.StatusBadRequest, `{"error":{"message":"tools are not supported","type":"invalid_request_error","code":"tools_not_supported"}}`)
	conv := env.newConversation(t, `{"model":"fake/m2"}`)

	events := env.post(t, context.Background(), conv, `{"content":"hi"}`, nil)
	wantTypes(t, events, "error:tools_not_supported done")
	if e, _ := events[0]["error"].(map[string]any); !strings.Contains(fmt.Sprint(e["message"]), "tools are not supported") {
		t.Errorf("error = %v, want the provider's message", e)
	}
	reqs := env.up.requests()
	if len(reqs) != 1 {
		t.Fatalf("provider got %d requests, want 1", len(reqs))
	}
	if _, ok := reqs[0]["tools"]; !ok {
		t.Error("the request had no tools")
	}
}

// The model is read on every turn: after a switch to a model that can call tools the
// next turn offers them.
func TestAgent_ToolsAfterModelChange(t *testing.T) {
	env := newAgentEnv(t, "allow", nil, textReply("ok"))
	conv := env.newConversation(t, `{"model":"fake/m0"}`)
	env.post(t, context.Background(), conv, `{"content":"one"}`, nil)
	var c conversationJSON
	env.gw.callJSON(t, "PATCH", fmt.Sprintf("/api/conversations/%d", conv), `{"model":"fake/m1"}`, http.StatusOK, &c)
	env.post(t, context.Background(), conv, `{"content":"two"}`, nil)

	reqs := env.up.requests()
	if len(reqs) != 2 {
		t.Fatalf("provider got %d requests, want 2", len(reqs))
	}
	_, first := reqs[0]["tools"]
	_, second := reqs[1]["tools"]
	if first || !second {
		t.Errorf("tools sent: first turn %v, second %v; want false, true", first, second)
	}
}

func TestAgent_ToolAllow(t *testing.T) {
	env := newAgentEnv(t, "allow", nil, toolReply("call_1", "srv__echo", `{"x":1}`), textReply("done"))
	conv := env.newConversation(t, `{"model":"fake/m1"}`)

	events := env.post(t, context.Background(), conv, `{"content":"use the tool"}`, nil)
	wantTypes(t, events, "message.start message.end tool_call tool_result:ok message.start delta message.end done")
	tc := events[2]
	if tc.str("server") != "srv" || tc.str("tool") != "echo" || fmt.Sprint(tc["arguments"]) != "map[x:1]" {
		t.Errorf("tool_call = %v", tc)
	}
	if tc["tool_call_id"] != events[3]["tool_call_id"] {
		t.Errorf("tool_result names another call: %v", events[3])
	}
	if got := fmt.Sprint(env.tools.calls); got != `[srv/echo {"x":1}]` {
		t.Errorf("tool calls = %s", got)
	}

	reqs := env.up.requests()
	if len(reqs) != 2 {
		t.Fatalf("provider got %d requests, want 2", len(reqs))
	}
	tools, _ := json.Marshal(reqs[0]["tools"])
	jsonEqual(t, []byte(`[{"type":"function","function":{"name":"srv__echo",
		"parameters":{"type":"object","properties":{"x":{"type":"number"}}}}}]`), tools)
	msgs, _ := json.Marshal(reqs[1]["messages"])
	jsonEqual(t, []byte(`[{"role":"user","content":"use the tool"},
		{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"srv__echo","arguments":"{\"x\":1}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"result"}]`), msgs)

	row := env.queryString(t, `SELECT status || ' ' || decision || ' ' || call_id || ' ' || result FROM tool_call`)
	if row != `ok auto call_1 [{"type":"text","text":"result"}]` {
		t.Errorf("tool_call row = %s", row)
	}
}

// A denied tool is not offered, and a call to it anyway is refused without running it.
func TestAgent_ToolDeny(t *testing.T) {
	env := newAgentEnv(t, "deny", nil, toolReply("call_1", "srv__echo", `{}`), textReply("ok"))
	conv := env.newConversation(t, `{"model":"fake/m1"}`)

	events := env.post(t, context.Background(), conv, `{"content":"x"}`, nil)
	wantTypes(t, events, "message.start message.end tool_call tool_result:denied message.start delta message.end done")
	if env.tools.count() != 0 {
		t.Error("a denied tool was called")
	}
	if _, ok := env.up.requests()[0]["tools"]; ok {
		t.Error("a denied tool was offered to the model")
	}
}

func TestAgent_Ask(t *testing.T) {
	tests := []struct {
		decision   string
		status     string
		called     bool
		permission string
	}{
		{"once", "ok", true, "ask"},
		{"always", "ok", true, "allow"},
		{"deny", "denied", false, "ask"},
	}
	for _, tt := range tests {
		t.Run(tt.decision, func(t *testing.T) {
			env := newAgentEnv(t, "ask", nil, toolReply("call_1", "srv__echo", `{}`), textReply("ok"))
			conv := env.newConversation(t, `{"model":"fake/m1"}`)

			events := env.post(t, context.Background(), conv, `{"content":"x"}`, func(ev event) {
				if ev.str("type") == "approval_required" {
					path := fmt.Sprintf("/api/tool-calls/%v/decision", ev["tool_call_id"])
					env.gw.callJSON(t, "POST", path, `{"decision":"`+tt.decision+`"}`, http.StatusNoContent, nil)
					resp, body := env.gw.call(t, "POST", path, `{"decision":"once"}`)
					wantError(t, resp, body, http.StatusConflict, "tool_call_not_pending")
				}
			})
			wantTypes(t, events, "message.start message.end tool_call approval_required tool_result:"+tt.status+
				" message.start delta message.end done")
			if called := env.tools.count() == 1; called != tt.called {
				t.Errorf("tool called = %v, want %v", called, tt.called)
			}
			if p := env.queryString(t, `SELECT permission FROM mcp_tool WHERE id = 1`); p != tt.permission {
				t.Errorf("permission = %s, want %s", p, tt.permission)
			}
			if d := env.queryString(t, `SELECT decision FROM tool_call`); d != tt.decision {
				t.Errorf("decision = %s, want %s", d, tt.decision)
			}
		})
	}
}

func TestAgent_AskTimeout(t *testing.T) {
	env := newAgentEnv(t, "ask", func(d *Deps) { d.ApprovalTimeout = 50 * time.Millisecond },
		toolReply("call_1", "srv__echo", `{}`), textReply("ok"))
	conv := env.newConversation(t, `{"model":"fake/m1"}`)

	events := env.post(t, context.Background(), conv, `{"content":"x"}`, nil)
	wantTypes(t, events, "message.start message.end tool_call approval_required tool_result:timeout message.start delta message.end done")
	if env.tools.count() != 0 {
		t.Error("the tool was called without a decision")
	}
	resp, body := env.gw.call(t, "POST", fmt.Sprintf("/api/tool-calls/%v/decision", events[2]["tool_call_id"]), `{"decision":"once"}`)
	wantError(t, resp, body, http.StatusConflict, "tool_call_not_pending")
}

func TestAgent_ToolLimit(t *testing.T) {
	env := newAgentEnv(t, "allow", func(d *Deps) { d.ToolCallLimit = 2 }, toolReply("call_1", "srv__echo", `{}`))
	conv := env.newConversation(t, `{"model":"fake/m1"}`)

	events := env.post(t, context.Background(), conv, `{"content":"x"}`, nil)
	call := "message.start message.end tool_call tool_result:ok "
	wantTypes(t, events, call+call+"message.start message.end error:tool_limit_reached done")
	if n := env.tools.count(); n != 2 {
		t.Errorf("tool called %d times, want 2", n)
	}
	// The call over the limit is answered too: the history stays valid for the next turn.
	if n := env.queryString(t, `SELECT count(*) FROM message WHERE role = 'tool'`); n != "3" {
		t.Errorf("tool messages = %s, want 3", n)
	}
}

// A client that leaves while a call waits for approval denies it; the turn ends, the
// history stays valid and the conversation is free again.
func TestAgent_ClientDisconnect(t *testing.T) {
	env := newAgentEnv(t, "ask", nil, toolReply("call_1", "srv__echo", `{}`), textReply("ok"))
	conv := env.newConversation(t, `{"model":"fake/m1"}`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env.post(t, ctx, conv, `{"content":"x"}`, func(ev event) {
		if ev.str("type") == "approval_required" {
			cancel()
		}
	})
	waitUntil(t, "the call to be denied", func() bool {
		return env.queryString(t, `SELECT status FROM tool_call`) == "denied" &&
			env.queryString(t, `SELECT count(*) FROM message WHERE role = 'tool'`) == "1"
	})
	if env.tools.count() != 0 {
		t.Error("the tool was called after the client left")
	}
	if n := len(env.up.requests()); n != 1 {
		t.Errorf("provider got %d requests, want 1: the turn must stop", n)
	}

	var events []event
	waitUntil(t, "the conversation to be free", func() bool {
		req, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/conversations/%d/messages", env.gw.url, conv), strings.NewReader(`{"content":"again"}`))
		req.Header.Set("Authorization", "Bearer "+testToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusConflict {
			return false
		}
		data, _ := io.ReadAll(resp.Body)
		for _, raw := range readEvents(t, data) {
			var ev event
			json.Unmarshal([]byte(raw), &ev)
			events = append(events, ev)
		}
		return true
	})
	// The provider's last reply repeats (text), so the next turn just answers.
	if got := types(events); !strings.HasSuffix(got, "message.end done") || strings.Contains(got, "error") {
		t.Errorf("next turn events = %s", got)
	}
}

// A tool call that is running when the client leaves is cancelled.
func TestAgent_ClientDisconnectDuringCall(t *testing.T) {
	env := newAgentEnv(t, "allow", nil, toolReply("call_1", "srv__echo", `{}`), textReply("ok"))
	env.tools.block = true
	conv := env.newConversation(t, `{"model":"fake/m1"}`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		waitUntil(t, "the tool call", func() bool { return env.tools.count() == 1 })
		cancel()
	}()
	env.post(t, ctx, conv, `{"content":"x"}`, nil)
	waitUntil(t, "the call to fail", func() bool {
		return env.queryString(t, `SELECT status FROM tool_call`) == "error"
	})
	if n := len(env.up.requests()); n != 1 {
		t.Errorf("provider got %d requests, want 1", n)
	}
}

func TestAgent_Errors(t *testing.T) {
	env := newAgentEnv(t, "allow", nil, textReply("ok"))
	conv := env.newConversation(t, `{"model":"fake/m1"}`)
	tests := []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"missing conversation", "/api/conversations/99/messages", `{"content":"x"}`, 404, "conversation_not_found"},
		{"empty content", fmt.Sprintf("/api/conversations/%d/messages", conv), `{"content":""}`, 400, "invalid_parameter"},
		{"no content", fmt.Sprintf("/api/conversations/%d/messages", conv), `{}`, 400, "invalid_parameter"},
		{"missing tool call", "/api/tool-calls/99/decision", `{"decision":"once"}`, 404, "tool_call_not_found"},
		{"bad decision", "/api/tool-calls/1/decision", `{"decision":"maybe"}`, 400, "invalid_parameter"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := env.gw.call(t, "POST", tt.path, tt.body)
			wantError(t, resp, body, tt.status, tt.code)
		})
	}
}

// A request the router refuses ends the turn with an error event and no assistant
// message; the user message stays.
func TestAgent_ModelError(t *testing.T) {
	env := newAgentEnv(t, "allow", nil, textReply("x"))
	// In the database but not in the gateway's snapshot: the router does not know it.
	env.exec(t, `INSERT INTO provider (code, name, kind, base_url) VALUES ('late', 'late', 'cloud', 'http://127.0.0.1:1')`)
	conv := env.newConversation(t, `{"model":"late/m1"}`)

	events := env.post(t, context.Background(), conv, `{"content":"x"}`, nil)
	wantTypes(t, events, "error:model_not_found done")
	if n := env.queryString(t, `SELECT group_concat(role) FROM message WHERE conversation_id = ?`, conv); n != "user" {
		t.Errorf("saved roles = %s, want user", n)
	}
	waitUntil(t, "the request log entry", func() bool {
		return env.queryString(t, `SELECT error_code FROM request_log WHERE conversation_id = ?`, conv) == "model_not_found"
	})
}

// After a reload the GUI rebuilds the turn from GET /api/conversations/{id}: each
// assistant message carries the calls it made, with the id the stream events used.
func TestAgent_ConversationHasMCPCalls(t *testing.T) {
	tests := []struct {
		name          string
		args          string
		wantArguments string
		wantStatus    string
		wantDecision  string
		wantResult    string
	}{
		{"called", `{"x":1}`, `{"x":1}`, "ok", "auto", `[{"type":"text","text":"result"}]`},
		{"broken arguments", `{"x":`, `"{\"x\":"`, "error", "auto",
			`[{"type":"text","text":"The tool was not called: its arguments are not valid JSON."}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newAgentEnv(t, "allow", nil, toolReply("call_1", "srv__echo", tt.args), textReply("done"))
			conv := env.newConversation(t, `{"model":"fake/m1"}`)
			events := env.post(t, context.Background(), conv, `{"content":"use the tool"}`, nil)
			if len(events) < 3 || events[2].str("type") != "tool_call" {
				t.Fatalf("events: %s", types(events))
			}

			var got struct {
				Messages []map[string]json.RawMessage `json:"messages"`
			}
			env.gw.callJSON(t, "GET", fmt.Sprintf("/api/conversations/%d", conv), "", http.StatusOK, &got)
			var roles []string
			for _, m := range got.Messages {
				var role string
				json.Unmarshal(m["role"], &role)
				_, has := m["mcp_calls"]
				roles = append(roles, fmt.Sprintf("%s:%v", role, has))
			}
			if fmt.Sprint(roles) != "[user:false assistant:true tool:false assistant:true]" {
				t.Fatalf("messages (role:has mcp_calls) = %v", roles)
			}
			jsonEqual(t, []byte(`[]`), got.Messages[3]["mcp_calls"])

			var calls []map[string]json.RawMessage
			if err := json.Unmarshal(got.Messages[1]["mcp_calls"], &calls); err != nil || len(calls) != 1 {
				t.Fatalf("mcp_calls = %s", got.Messages[1]["mcp_calls"])
			}
			c := calls[0]
			jsonEqual(t, []byte(fmt.Sprint(events[2]["tool_call_id"])), c["id"])
			jsonEqual(t, []byte(`"call_1"`), c["tool_call_id"])
			jsonEqual(t, []byte(`"srv"`), c["server"])
			jsonEqual(t, []byte(`"echo"`), c["tool"])
			jsonEqual(t, []byte(tt.wantArguments), c["arguments"])
			jsonEqual(t, []byte(`"`+tt.wantStatus+`"`), c["status"])
			jsonEqual(t, []byte(`"`+tt.wantDecision+`"`), c["decision"])
			jsonEqual(t, []byte(tt.wantResult), c["result"])
			var created time.Time
			if err := json.Unmarshal(c["created_at"], &created); err != nil || created.IsZero() {
				t.Errorf("created_at = %s", c["created_at"])
			}
		})
	}
}
