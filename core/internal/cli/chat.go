package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/robertkozinov/llm-hub/core/internal/sse"
)

const chatHelp = "Type /exit or press Ctrl+D to quit, /model <provider>/<model> to switch models, Ctrl+C to stop an answer."

func newChatCmd(dataDir *dataDirFlag) *cobra.Command {
	var model, skill string
	var cont int64
	cmd := &cobra.Command{
		Use:   "chat",
		Short: "Chat with a model in the terminal; chats are saved and shown in the GUI",
		Long: "Chat with a model in the terminal. Models can call the tools of your MCP servers;\n" +
			"a tool with the ask permission asks you first.\n\n" +
			"With stdin not a terminal, llmhub chat sends it as one message, prints the answer\n" +
			"and exits; tools that need your approval are denied.",
		Example: "  llmhub chat --model ollama/llama3.2\n" +
			"  llmhub chat --model openai/gpt-4o --skill translator\n" +
			"  llmhub chat --continue 12\n" +
			"  echo \"Summarize RFC 2616 in one line\" | llmhub chat --model anthropic/claude-haiku-4-5",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if model == "" && cont == 0 {
				return errors.New("pick a model with --model <provider>/<model> (see llmhub models list) or continue a chat with --continue <id>")
			}
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			s := &chatSession{c: c, out: cmd.OutOrStdout(), status: cmd.ErrOrStderr()}
			if !isTerminal(cmd.InOrStdin()) {
				return s.once(cmd.Context(), cmd.InOrStdin(), model, skill, cont)
			}
			s.interactive = true
			s.color = isTerminal(cmd.OutOrStdout())

			// Ctrl+C stops the answer, not the chat: serve's root context is cancelled by the
			// first Ctrl+C, so the chat lives on a context of its own.
			ctx, quit := context.WithCancel(context.WithoutCancel(cmd.Context()))
			defer quit()
			sig := make(chan os.Signal, 1)
			signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
			defer signal.Stop(sig)
			go func() {
				for {
					select {
					case v := <-sig:
						if v == syscall.SIGTERM {
							quit()
							return
						}
						s.interrupt()
					case <-ctx.Done():
						return
					}
				}
			}()
			return s.run(ctx, readLines(ctx, cmd.InOrStdin()), model, skill, cont)
		},
	}
	cmd.Flags().StringVar(&model, "model", "", "model as <provider>/<model>, see llmhub models list")
	cmd.Flags().StringVar(&skill, "skill", "", "name of a skill: its prompt becomes the system message")
	cmd.Flags().Int64Var(&cont, "continue", 0, "id of a saved chat to continue")
	return cmd
}

type conversation struct {
	ID    int64  `json:"id"`
	Model string `json:"model"`
}

type chatSession struct {
	c           *apiClient
	conv        conversation
	out         io.Writer // the answer
	status      io.Writer // everything else: tool calls, errors, prompts
	interactive bool      // stdin is a terminal: ask about tools, many turns
	color       bool

	mu         sync.Mutex
	cancelTurn context.CancelFunc // nil between turns
}

// once runs one turn with all of stdin as the message: echo "..." | llmhub chat.
func (s *chatSession) once(ctx context.Context, in io.Reader, model, skill string, cont int64) error {
	b, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	text := strings.TrimSpace(string(b))
	if text == "" {
		return errors.New("stdin is empty: pipe the message to send, or run llmhub chat in a terminal")
	}
	if err := s.open(ctx, model, skill, cont); err != nil {
		return err
	}
	return s.turn(ctx, nil, text)
}

func (s *chatSession) run(ctx context.Context, lines <-chan string, model, skill string, cont int64) error {
	if err := s.open(ctx, model, skill, cont); err != nil {
		return err
	}
	fmt.Fprintf(s.status, "Chat %d with %s. %s\n", s.conv.ID, s.conv.Model, chatHelp)
	for {
		fmt.Fprint(s.status, s.dim("> "))
		var line string
		var ok bool
		select {
		case line, ok = <-lines:
		case <-ctx.Done():
		}
		if !ok {
			fmt.Fprintf(s.status, "\nThe chat is saved: continue it with llmhub chat --continue %d\n", s.conv.ID)
			return nil
		}
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case line == "/exit" || line == "/quit":
			fmt.Fprintf(s.status, "The chat is saved: continue it with llmhub chat --continue %d\n", s.conv.ID)
			return nil
		case line == "/model" || strings.HasPrefix(line, "/model "):
			s.switchModel(ctx, strings.TrimSpace(strings.TrimPrefix(line, "/model")))
		case strings.HasPrefix(line, "/"):
			fmt.Fprintln(s.status, chatHelp)
		default:
			turnCtx, cancel := context.WithCancel(ctx)
			s.mu.Lock()
			s.cancelTurn = cancel
			s.mu.Unlock()
			err := s.turn(turnCtx, lines, line)
			s.mu.Lock()
			s.cancelTurn = nil
			s.mu.Unlock()
			// Read before cancel below, which ends turnCtx after every turn.
			interrupted := turnCtx.Err() != nil
			cancel()
			switch {
			case ctx.Err() != nil:
				return nil
			case interrupted:
				fmt.Fprintln(s.status, s.dim("(stopped)"))
			case err != nil:
				fmt.Fprintln(s.status, "Error:", err)
			}
		}
	}
}

// interrupt is Ctrl+C: it stops the answer, or reminds how to quit at the prompt.
func (s *chatSession) interrupt() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancelTurn != nil {
		s.cancelTurn()
		return
	}
	fmt.Fprintf(s.status, "\n%s\n%s", chatHelp, s.dim("> "))
}

// open creates the chat or loads the one to continue, and applies --model and --skill.
func (s *chatSession) open(ctx context.Context, model, skill string, cont int64) error {
	var skillID *int64
	if skill != "" {
		id, err := s.skillID(ctx, skill)
		if err != nil {
			return err
		}
		skillID = &id
	}
	if cont == 0 {
		req := map[string]any{"model": model, "source": "cli"}
		if skillID != nil {
			req["skill_id"] = *skillID
		}
		return s.c.do(ctx, http.MethodPost, "/api/conversations", req, &s.conv)
	}
	if err := s.c.do(ctx, http.MethodGet, conversationPath(cont), nil, &s.conv); err != nil {
		return err
	}
	patch := map[string]any{}
	if model != "" && model != s.conv.Model {
		patch["model"] = model
	}
	if skillID != nil {
		patch["skill_id"] = *skillID
	}
	if len(patch) == 0 {
		return nil
	}
	return s.c.do(ctx, http.MethodPatch, conversationPath(cont), patch, &s.conv)
}

func (s *chatSession) skillID(ctx context.Context, name string) (int64, error) {
	var res struct {
		Data []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := s.c.do(ctx, http.MethodGet, "/api/skills", nil, &res); err != nil {
		return 0, err
	}
	for _, sk := range res.Data {
		if strings.EqualFold(sk.Name, name) {
			return sk.ID, nil
		}
	}
	return 0, fmt.Errorf("no skill named %q: create it in the GUI first", name)
}

func (s *chatSession) switchModel(ctx context.Context, model string) {
	if model == "" {
		fmt.Fprintf(s.status, "The model is %s. Switch with /model <provider>/<model>\n", s.conv.Model)
		return
	}
	if err := s.c.do(ctx, http.MethodPatch, conversationPath(s.conv.ID), map[string]string{"model": model}, &s.conv); err != nil {
		fmt.Fprintln(s.status, "Error:", err)
		return
	}
	fmt.Fprintf(s.status, "The model is %s now\n", s.conv.Model)
}

func conversationPath(id int64) string { return "/api/conversations/" + strconv.FormatInt(id, 10) }

// chatEvent is any event of the message stream; type says which fields are set.
type chatEvent struct {
	Type       string          `json:"type"`
	Content    json.RawMessage `json:"content"` // a string in delta, MCP content in tool_result
	Reasoning  string          `json:"reasoning"`
	ToolCallID int64           `json:"tool_call_id"`
	Server     string          `json:"server"`
	Tool       string          `json:"tool"`
	Arguments  json.RawMessage `json:"arguments"`
	Status     string          `json:"status"`
	Error      *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// turn sends one message and prints the stream until done. lines answers tool
// approvals; nil denies them. The error is the first error event of the turn.
func (s *chatSession) turn(ctx context.Context, lines <-chan string, text string) error {
	resp, err := s.c.send(ctx, http.MethodPost, conversationPath(s.conv.ID)+"/messages", map[string]string{"content": text})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	p := &turnPrinter{s: s, tools: map[int64]string{}}
	defer p.endLine()
	var turnErr error
	r := sse.NewReader(resp.Body, 0)
	for {
		raw, err := r.Next()
		if err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return turnErr
			}
			return fmt.Errorf("the answer stream broke: %w", err)
		}
		var ev chatEvent
		if err := json.Unmarshal(raw.Data, &ev); err != nil {
			continue // an event of a newer serve
		}
		switch ev.Type {
		case "delta":
			var content string
			json.Unmarshal(ev.Content, &content)
			p.delta(content, ev.Reasoning)
		case "tool_call":
			p.toolCall(ev)
		case "approval_required":
			if err := s.approve(ctx, p, lines, ev); err != nil && ctx.Err() == nil {
				p.statusLine("Error: " + err.Error())
			}
		case "tool_result":
			p.toolResult(ev)
		case "error":
			msg := "the turn failed"
			if ev.Error != nil && ev.Error.Message != "" {
				msg = ev.Error.Message
			}
			if turnErr == nil {
				turnErr = errors.New(msg)
			}
			if s.interactive {
				p.statusLine("Error: " + msg)
			}
		case "done":
			return turnErr
		}
	}
}

// approve asks the user about a tool call and sends the decision.
func (s *chatSession) approve(ctx context.Context, p *turnPrinter, lines <-chan string, ev chatEvent) error {
	name := ev.Server + "/" + ev.Tool
	decision := "deny"
	if lines == nil {
		p.statusLine(fmt.Sprintf("Denied %s: it needs your approval, run llmhub chat in a terminal or llmhub mcp allow %s %s",
			name, ev.Server, ev.Tool))
	} else {
		decision = s.ask(ctx, p, lines, name)
	}
	if ctx.Err() != nil {
		return nil
	}
	path := "/api/tool-calls/" + strconv.FormatInt(ev.ToolCallID, 10) + "/decision"
	return s.c.do(ctx, http.MethodPost, path, map[string]string{"decision": decision}, nil)
}

func (s *chatSession) ask(ctx context.Context, p *turnPrinter, lines <-chan string, name string) string {
	p.endLine()
	for {
		fmt.Fprintf(s.status, "Allow %s? [y]es once / [a]lways / [n]o: ", name)
		select {
		case <-ctx.Done():
			return "deny"
		case line, ok := <-lines:
			if !ok {
				return "deny"
			}
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "y", "yes":
				return "once"
			case "a", "always":
				return "always"
			case "n", "no":
				return "deny"
			}
		}
	}
}

// turnPrinter keeps the answer, the reasoning and the status lines from running into
// each other.
type turnPrinter struct {
	s         *chatSession
	tools     map[int64]string // tool call id → server/tool
	midLine   bool             // the last write did not end with a newline
	reasoning bool             // the last write was reasoning
}

func (p *turnPrinter) delta(content, reasoning string) {
	if reasoning != "" && p.s.interactive {
		if !p.reasoning {
			p.endLine()
		}
		fmt.Fprint(p.s.status, p.s.dim(reasoning))
		p.reasoning, p.midLine = true, !strings.HasSuffix(reasoning, "\n")
	}
	if content != "" {
		if p.reasoning {
			p.endLine()
			p.reasoning = false
		}
		fmt.Fprint(p.s.out, content)
		p.midLine = !strings.HasSuffix(content, "\n")
	}
}

func (p *turnPrinter) toolCall(ev chatEvent) {
	name := ev.Server + "/" + ev.Tool
	p.tools[ev.ToolCallID] = name
	p.statusLine(p.s.dim("→ " + name + " " + shorten(string(ev.Arguments), 60)))
}

func (p *turnPrinter) toolResult(ev chatEvent) {
	name := p.tools[ev.ToolCallID]
	if ev.Status == "ok" {
		p.statusLine(p.s.dim("✓ " + name))
		return
	}
	line := "✗ " + name + ": " + ev.Status
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(ev.Content, &parts) == nil && len(parts) > 0 && parts[0].Text != "" {
		line += ", " + shorten(parts[0].Text, 80)
	}
	p.statusLine(p.s.dim(line))
}

func (p *turnPrinter) statusLine(line string) {
	p.endLine()
	p.reasoning = false
	fmt.Fprintln(p.s.status, line)
}

func (p *turnPrinter) endLine() {
	if p.midLine {
		w := p.s.out
		if p.reasoning {
			w = p.s.status
		}
		fmt.Fprintln(w)
		p.midLine = false
	}
}

func (s *chatSession) dim(text string) string {
	if !s.color {
		return text
	}
	return "\x1b[2m" + text + "\x1b[0m"
}

// readLines feeds the lines of in to the channel and closes it at the end of in.
// The reader runs in the background, so that a prompt can wait for a line or Ctrl+C.
func readLines(ctx context.Context, in io.Reader) <-chan string {
	ch := make(chan string)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			select {
			case ch <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch
}

func isTerminal(v any) bool {
	f, ok := v.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}
