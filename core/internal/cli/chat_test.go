package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// streamTurn answers POST /api/conversations/7/messages with events; an
// approval_required event waits for the decision, and decisions gets it.
func streamTurn(t *testing.T, f *fakeServe, events ...string) (decisions <-chan string) {
	t.Helper()
	got := make(chan string, 1)
	f.mux.HandleFunc("POST /api/tool-calls/{id}/decision", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Decision string `json:"decision"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		got <- r.PathValue("id") + " " + req.Decision
		w.WriteHeader(http.StatusNoContent)
	})
	f.mux.HandleFunc("POST /api/conversations/7/messages", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range events {
			fmt.Fprintf(w, "data: %s\n\n", ev)
			w.(http.Flusher).Flush()
			if strings.Contains(ev, `"approval_required"`) {
				select {
				case d := <-got:
					got <- d // for the test
				case <-time.After(5 * time.Second):
					t.Error("no decision for the tool call")
					return
				case <-r.Context().Done():
					return
				}
			}
		}
	})
	return got
}

var toolTurn = []string{
	`{"type":"message.start","message_id":1}`,
	`{"type":"delta","reasoning":"thinking hard"}`,
	`{"type":"delta","content":"Let me look."}`,
	`{"type":"message.end","message_id":1,"finish_reason":"tool_calls","usage":null}`,
	`{"type":"tool_call","tool_call_id":5,"server":"fs","tool":"read_file","arguments":{"path":"/tmp/a"}}`,
	`{"type":"approval_required","tool_call_id":5,"server":"fs","tool":"read_file","arguments":{"path":"/tmp/a"}}`,
	`{"type":"tool_result","tool_call_id":5,"status":"denied","content":[{"type":"text","text":"the user denied the call"}]}`,
	`{"type":"message.start","message_id":2}`,
	`{"type":"delta","content":"It is "}`,
	`{"type":"delta","content":"secret."}`,
	`{"type":"message.end","message_id":2,"finish_reason":"stop","usage":null}`,
	`{"type":"done"}`,
}

func TestChat_Pipe(t *testing.T) {
	f := newFakeServe(t)
	f.answer("POST /api/conversations", http.StatusCreated, `{"id":7,"model":"fake/m1","source":"cli"}`)
	decisions := streamTurn(t, f, toolTurn...)

	stdout, stderr, err := llmhubSplit(t, f.dir, "What is in /tmp/a?\n", "chat", "--model", "fake/m1")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if want := "Let me look.\nIt is secret.\n"; stdout != want {
		t.Errorf("stdout = %q, want only the answer %q", stdout, want)
	}
	if !strings.Contains(stderr, "Denied fs/read_file") || !strings.Contains(stderr, "✗ fs/read_file: denied") {
		t.Errorf("stderr does not tell about the denied tool:\n%s", stderr)
	}
	if strings.Contains(stdout+stderr, "thinking hard") {
		t.Error("reasoning is printed in the pipe mode")
	}
	if d := <-decisions; d != "5 deny" {
		t.Errorf("decision = %q, want 5 deny", d)
	}
	for _, want := range []string{
		`POST /api/conversations {"model":"fake/m1","source":"cli"}`,
		`POST /api/conversations/7/messages {"content":"What is in /tmp/a?"}`,
	} {
		if !f.requested(want) {
			t.Errorf("serve did not get %s; got:\n%s", want, strings.Join(f.requests(), "\n"))
		}
	}
}

func TestChat_PipeErrorEvent(t *testing.T) {
	f := newFakeServe(t)
	f.answer("POST /api/conversations", http.StatusCreated, `{"id":7,"model":"fake/m1"}`)
	streamTurn(t, f, `{"type":"error","error":{"message":"model m1 is overloaded"}}`, `{"type":"done"}`)

	_, _, err := llmhubSplit(t, f.dir, "hi", "chat", "--model", "fake/m1")
	if err == nil || err.Error() != "model m1 is overloaded" {
		t.Errorf("err = %v, want the message of the error event", err)
	}
}

func TestChat_Continue(t *testing.T) {
	f := newFakeServe(t)
	f.answer("GET /api/skills", http.StatusOK, `{"data":[{"id":4,"name":"Translator"}]}`)
	f.answer("GET /api/conversations/7", http.StatusOK, `{"id":7,"model":"fake/m1"}`)
	f.answer("PATCH /api/conversations/7", http.StatusOK, `{"id":7,"model":"fake/m2"}`)
	streamTurn(t, f, `{"type":"delta","content":"ok"}`, `{"type":"done"}`)

	stdout, _, err := llmhubSplit(t, f.dir, "hi", "chat", "--continue", "7", "--model", "fake/m2", "--skill", "translator")
	if err != nil || stdout != "ok\n" {
		t.Fatalf("stdout = %q, err = %v", stdout, err)
	}
	if want := `PATCH /api/conversations/7 {"model":"fake/m2","skill_id":4}`; !f.requested(want) {
		t.Errorf("serve did not get %s; got:\n%s", want, strings.Join(f.requests(), "\n"))
	}
	if f.requested("POST /api/conversations ") {
		t.Error("a new chat was created instead of continuing")
	}
}

func TestChat_Errors(t *testing.T) {
	f := newFakeServe(t)
	f.answer("GET /api/skills", http.StatusOK, `{"data":[]}`)
	tests := []struct {
		name  string
		dir   string
		stdin string
		args  []string
		err   string
	}{
		{"no model", f.dir, "hi", []string{"chat"}, "llmhub models list"},
		{"serve not running", t.TempDir(), "hi", []string{"chat", "--model", "fake/m1"}, "llmhub serve is not running"},
		{"empty stdin", f.dir, " \n", []string{"chat", "--model", "fake/m1"}, "stdin is empty"},
		{"unknown skill", f.dir, "hi", []string{"chat", "--model", "fake/m1", "--skill", "nope"}, `no skill named "nope"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := llmhubSplit(t, tt.dir, tt.stdin, tt.args...); err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("err = %v, want one with %q", err, tt.err)
			}
		})
	}
}

// The terminal mode cannot be reached through a strings.Reader, so the test drives
// the session itself, as a terminal would.
func TestChat_Interactive(t *testing.T) {
	f := newFakeServe(t)
	f.answer("POST /api/conversations", http.StatusCreated, `{"id":7,"model":"fake/m1"}`)
	f.answer("PATCH /api/conversations/7", http.StatusOK, `{"id":7,"model":"fake/m2"}`)
	decisions := streamTurn(t, f, toolTurn...)
	c, err := newAPIClient(f.dir)
	if err != nil {
		t.Fatal(err)
	}

	var out, status bytes.Buffer
	s := &chatSession{c: c, out: &out, status: &status, interactive: true}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// "maybe" is not an answer: the question is asked again.
	lines := readLines(ctx, strings.NewReader("What is in /tmp/a?\nmaybe\na\n/model fake/m2\n/exit\n"))
	if err := s.run(ctx, lines, "fake/m1", "", 0); err != nil {
		t.Fatal(err)
	}

	if d := <-decisions; d != "5 always" {
		t.Errorf("decision = %q, want 5 always", d)
	}
	if got := strings.Count(status.String(), "Allow fs/read_file? [y]es once / [a]lways / [n]o"); got != 2 {
		t.Errorf("asked %d times, want 2:\n%s", got, status.String())
	}
	for _, want := range []string{"thinking hard", "→ fs/read_file", "The model is fake/m2", "llmhub chat --continue 7"} {
		if !strings.Contains(status.String(), want) {
			t.Errorf("status has no %q:\n%s", want, status.String())
		}
	}
	if !strings.Contains(out.String(), "It is secret.") {
		t.Errorf("answer = %q", out.String())
	}
	// Only Ctrl+C stops a turn; a finished one must not say so.
	if strings.Contains(status.String(), "(stopped)") {
		t.Errorf("a finished turn is reported as stopped:\n%s", status.String())
	}
}

// A failed turn in the terminal says so once, and the chat goes on.
func TestChat_InteractiveErrorOnce(t *testing.T) {
	f := newFakeServe(t)
	f.answer("POST /api/conversations", http.StatusCreated, `{"id":7,"model":"fake/m1"}`)
	streamTurn(t, f, `{"type":"error","error":{"message":"model m1 is overloaded"}}`, `{"type":"done"}`)
	c, err := newAPIClient(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	var out, status bytes.Buffer
	s := &chatSession{c: c, out: &out, status: &status, interactive: true}
	lines := readLines(t.Context(), strings.NewReader("hi\n/exit\n"))
	if err := s.run(t.Context(), lines, "fake/m1", "", 0); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(status.String(), "model m1 is overloaded"); got != 1 {
		t.Errorf("error printed %d times, want 1:\n%s", got, status.String())
	}
}

// The same chat through a real serve: the contract of the routes, not of the fake.
func TestChat_RealServe(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, part := range []string{"Hello", " from m1"} {
			fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m1\","+
				"\"choices\":[{\"index\":0,\"delta\":{\"content\":%q},\"finish_reason\":null}]}\n\n", part)
		}
		io.WriteString(w, `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"m1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(up.Close)
	dir, keys := newDataDir(t, up.URL)
	start(t, serveOptions{DataDir: dir, Secrets: keys})

	stdout, stderr, err := llmhubSplit(t, dir, "hi", "chat", "--model", "fake/m1")
	if err != nil || stdout != "Hello from m1\n" {
		t.Fatalf("stdout = %q, err = %v\n%s", stdout, err, stderr)
	}
	var list struct {
		Data []conversation `json:"data"`
	}
	c, _ := newAPIClient(dir)
	if err := c.do(t.Context(), http.MethodGet, "/api/conversations", nil, &list); err != nil || len(list.Data) != 1 {
		t.Fatalf("conversations: %v, %+v", err, list)
	}
	stdout, stderr, err = llmhubSplit(t, dir, "again", "chat", "--continue", fmt.Sprint(list.Data[0].ID))
	if err != nil || stdout != "Hello from m1\n" {
		t.Fatalf("--continue: stdout = %q, err = %v\n%s", stdout, err, stderr)
	}
	var conv struct {
		Source   string `json:"source"`
		Messages []struct {
			Role string `json:"role"`
		} `json:"messages"`
	}
	if err := c.do(t.Context(), http.MethodGet, conversationPath(list.Data[0].ID), nil, &conv); err != nil {
		t.Fatal(err)
	}
	if conv.Source != "cli" || len(conv.Messages) != 4 {
		t.Errorf("saved chat: source %q, %d messages; want cli and 4", conv.Source, len(conv.Messages))
	}
}
