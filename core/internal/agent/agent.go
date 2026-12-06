// Package agent is the agent loop of our own chats (ADR 13): the model answers, calls
// MCP tools under the user's permissions, gets their results and answers again.
// /v1 never runs it: third-party programs handle tools themselves.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// Model sends a chat request through the gateway's router and writes it to the request
// log with the conversation. Errors are *llm.APIError, both from ChatStream and Recv.
type Model interface {
	ChatStream(ctx context.Context, conversationID int64, req *llm.ChatRequest) (provider.Stream, error)
}

// Emit sends one event to the client. Its error is ignored: a client that left is seen
// through the context.
type Emit func(event any) error

type Runner struct {
	DB        *store.DB
	Model     Model
	Tools     ToolCaller
	Approvals *Approvals
	Logger    *slog.Logger
	// CanCallTools tells whether the catalog says the model ("<provider>/<model>") can
	// call tools; nil or false: the model gets no tools (decision 9).
	CanCallTools func(model string) bool

	// Zero means the value from package defaults.
	ToolCallLimit   int
	ApprovalTimeout time.Duration

	mu   sync.Mutex
	busy map[int64]bool
}

// Lock takes the conversation for one turn; false if a turn already runs in it: two
// turns would interleave their messages.
func (r *Runner) Lock(conversationID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.busy == nil {
		r.busy = map[int64]bool{}
	}
	if r.busy[conversationID] {
		return false
	}
	r.busy[conversationID] = true
	return true
}

func (r *Runner) Unlock(conversationID int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.busy, conversationID)
}

// turn is one user message and everything the loop does for it.
type turn struct {
	*Runner
	ctx   context.Context // ends when the client leaves or the gateway stops
	store context.Context // for writes: history stays whole after the client left
	conv  store.Conversation
	user  llm.Content
	emit  Emit
	tools toolSet
	calls int
}

// Run saves the user message and runs the loop until the model answers without tool
// calls, or something stops it. Events go to emit; the caller sends done after it.
// Every message is saved as it is made, so the history is valid for the next turn
// whatever happens.
func (r *Runner) Run(ctx context.Context, conv store.Conversation, content llm.Content, emit Emit) {
	t := &turn{Runner: r, ctx: ctx, store: context.WithoutCancel(ctx), conv: conv, user: content, emit: emit}
	if err := t.run(); err != nil {
		r.Logger.Error("agent turn", "conversation", conv.ID, "error", err)
		t.fail(&llm.APIError{HTTPStatus: http.StatusInternalServerError, Message: "internal gateway error",
			Type: "api_error", Code: "internal_error"})
	}
}

func (t *turn) run() error {
	if _, err := t.save(llm.Message{Role: "user", Content: t.user}); err != nil {
		return err
	}
	system, err := t.systemPrompt()
	if err != nil {
		return err
	}
	if err := t.loadTools(); err != nil {
		return err
	}
	for {
		history, err := t.history()
		if err != nil {
			return err
		}
		req := &llm.ChatRequest{
			Model:         t.conv.Model,
			Messages:      append(system, history...),
			Stream:        true,
			StreamOptions: &llm.StreamOptions{IncludeUsage: true},
			Tools:         t.tools.defs,
		}
		msgID, msg, ok, err := t.answer(req)
		if err != nil || !ok || len(msg.ToolCalls) == 0 {
			return err
		}
		if stop, err := t.runTools(msgID, msg.ToolCalls); stop || err != nil {
			return err
		}
	}
}

func (t *turn) systemPrompt() ([]llm.Message, error) {
	if t.conv.SkillID == nil {
		return nil, nil
	}
	sk, err := t.DB.Skill(t.store, *t.conv.SkillID)
	if errors.Is(err, store.ErrSkillNotFound) {
		return nil, nil // deleted after the conversation was read
	}
	if err != nil {
		return nil, err
	}
	return []llm.Message{{Role: "system", Content: llm.Content{Text: &sk.Prompt}}}, nil
}

// loadTools offers tools only to a model the catalog says can call them (decision 9).
func (t *turn) loadTools() error {
	if t.CanCallTools == nil || !t.CanCallTools(t.conv.Model) {
		return nil
	}
	tools, err := t.DB.AgentTools(t.store)
	if err != nil {
		return err
	}
	t.tools = newToolSet(tools)
	return nil
}

func (t *turn) history() ([]llm.Message, error) {
	stored, err := t.DB.Messages(t.store, t.conv.ID)
	if err != nil {
		return nil, err
	}
	out := make([]llm.Message, 0, len(stored))
	for _, m := range stored {
		var msg llm.Message
		if err := json.Unmarshal(m.Message, &msg); err != nil {
			return nil, fmt.Errorf("message %d: %w", m.ID, err)
		}
		out = append(out, msg)
	}
	return out, nil
}

func (t *turn) save(m llm.Message) (int64, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	return t.DB.AddMessage(t.store, t.conv.ID, m.Role, b)
}

func (t *turn) fail(e *llm.APIError) {
	t.emit(ErrorEvent{Type: EventError, Error: e})
}

// answer streams one model answer to the client and saves it. ok is false when the
// turn must stop: the model failed (the error event is sent) or the client left.
func (t *turn) answer(req *llm.ChatRequest) (msgID int64, msg llm.Message, ok bool, err error) {
	stream, err := t.Model.ChatStream(t.ctx, t.conv.ID, req)
	if err != nil {
		t.modelFailed(err)
		return 0, msg, false, nil
	}
	defer stream.Close()

	// The row exists from the start so that message.start can name it.
	msgID, err = t.save(llm.Message{Role: "assistant", Content: llm.Content{Null: true}})
	if err != nil {
		return 0, msg, false, err
	}
	t.emit(MessageStart{Type: EventMessageStart, MessageID: msgID})

	var acc accumulator
	var finish *string
	var usage *llm.Usage
	for {
		chunk, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.modelFailed(err)
			// What arrived stays, without tool calls nobody will answer; nothing arrived: no row.
			if acc.empty() {
				return 0, msg, false, t.DB.DeleteMessage(t.store, msgID)
			}
			return 0, msg, false, t.update(msgID, acc.message(false))
		}
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		ch := chunk.Choices[0]
		if ch.FinishReason != nil {
			finish = ch.FinishReason
		}
		if ch.Delta == nil {
			continue
		}
		acc.add(ch.Delta)
		d := Delta{Type: EventDelta, Reasoning: reasoningText(ch.Delta)}
		if ch.Delta.Content.Text != nil {
			d.Content = *ch.Delta.Content.Text
		}
		if d.Content != "" || d.Reasoning != "" {
			t.emit(d)
		}
	}

	msg = acc.message(true)
	if err := t.update(msgID, msg); err != nil {
		return 0, msg, false, err
	}
	t.emit(MessageEnd{Type: EventMessageEnd, MessageID: msgID, FinishReason: finish, Usage: usage})
	return msgID, msg, true, nil
}

func (t *turn) modelFailed(err error) {
	if t.ctx.Err() != nil {
		return // the client left or the gateway stops: the server says so if it can
	}
	var e *llm.APIError
	if !errors.As(err, &e) {
		e = provider.MapError(err)
	}
	t.fail(e)
}

func (t *turn) update(id int64, m llm.Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return t.DB.UpdateMessage(t.store, id, b)
}

// reasoningText is the reasoning text of a delta: "reasoning" from our adapters and
// OpenRouter, "reasoning_content" from DeepSeek and others.
func reasoningText(d *llm.Message) string {
	for _, k := range []string{"reasoning", "reasoning_content"} {
		var s string
		if raw, ok := d.Extra[k]; ok && json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
	}
	return ""
}
