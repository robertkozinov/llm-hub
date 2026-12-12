package agent

import (
	"encoding/json"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// accumulator rebuilds the whole assistant message from stream deltas, keeping what
// the next request must send back: reasoning_details with their signatures, tool call
// extra_content, provider_content.
type accumulator struct {
	content   strings.Builder
	hasText   bool
	toolCalls []llm.ToolCall // by index
	extra     map[string]json.RawMessage
	details   []map[string]json.RawMessage // reasoning_details items by their index
}

func (a *accumulator) add(d *llm.Message) {
	if d.Content.Text != nil {
		a.content.WriteString(*d.Content.Text)
		a.hasText = true
	}
	for _, tc := range d.ToolCalls {
		a.addToolCall(tc)
	}
	for k, v := range d.Extra {
		if k == "reasoning_details" {
			a.addDetails(v)
			continue
		}
		if a.extra == nil {
			a.extra = map[string]json.RawMessage{}
		}
		a.extra[k] = mergeValue(k, a.extra[k], v)
	}
}

func (a *accumulator) addToolCall(tc llm.ToolCall) {
	i := len(a.toolCalls)
	if tc.Index != nil && *tc.Index >= 0 && *tc.Index < i+64 { // a broken index must not allocate gigabytes
		i = *tc.Index
	}
	for len(a.toolCalls) <= i {
		a.toolCalls = append(a.toolCalls, llm.ToolCall{Function: &llm.FunctionCall{}})
	}
	cur := &a.toolCalls[i]
	if tc.ID != "" {
		cur.ID = tc.ID
	}
	if tc.Type != "" {
		cur.Type = tc.Type
	}
	if f := tc.Function; f != nil {
		if f.Name != "" {
			cur.Function.Name = f.Name
		}
		cur.Function.Arguments += f.Arguments
		for k, v := range f.Extra {
			setExtra(&cur.Function.Extra, k, v)
		}
	}
	for k, v := range tc.Extra {
		setExtra(&cur.Extra, k, v)
	}
}

// addDetails merges reasoning_details items by "index": text arrives in pieces, the
// signature at the end. Items without an index are whole.
func (a *accumulator) addDetails(raw json.RawMessage) {
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return
	}
	for _, item := range items {
		var idx *int
		if v, ok := item["index"]; ok {
			json.Unmarshal(v, &idx)
		}
		if idx == nil || *idx < 0 || *idx > len(a.details)+1000 {
			a.details = append(a.details, item)
			continue
		}
		for len(a.details) <= *idx {
			a.details = append(a.details, nil)
		}
		if a.details[*idx] == nil {
			a.details[*idx] = map[string]json.RawMessage{}
		}
		for k, v := range item {
			a.details[*idx][k] = mergeValue(k, a.details[*idx][k], v)
		}
	}
}

// streamedText are the fields whose deltas are pieces of one string; other fields
// (type, format, provider_content) come whole and the newest wins.
var streamedText = map[string]bool{
	"text": true, "summary": true, "signature": true,
	"reasoning": true, "reasoning_content": true, "refusal": true,
}

func mergeValue(key string, old, v json.RawMessage) json.RawMessage {
	var a, b string
	if streamedText[key] && old != nil && json.Unmarshal(old, &a) == nil && json.Unmarshal(v, &b) == nil {
		joined, _ := json.Marshal(a + b)
		return joined
	}
	return v
}

func setExtra(m *map[string]json.RawMessage, k string, v json.RawMessage) {
	if *m == nil {
		*m = map[string]json.RawMessage{}
	}
	(*m)[k] = v
}

// message is the assistant message so far. withTools false leaves out tool calls: a
// message cut off mid-stream must not carry calls nobody answers.
func (a *accumulator) message(withTools bool) llm.Message {
	m := llm.Message{Role: "assistant", Extra: map[string]json.RawMessage{}}
	if a.hasText {
		s := a.content.String()
		m.Content.Text = &s
	} else {
		m.Content.Null = true
	}
	for k, v := range a.extra {
		m.Extra[k] = v
	}
	var details []map[string]json.RawMessage
	for _, d := range a.details {
		if d != nil {
			details = append(details, d)
		}
	}
	if details != nil {
		m.Extra["reasoning_details"], _ = json.Marshal(details)
	}
	if withTools {
		for _, tc := range a.toolCalls {
			if tc.Function.Name == "" && tc.ID == "" {
				continue
			}
			if tc.Type == "" {
				tc.Type = "function"
			}
			m.ToolCalls = append(m.ToolCalls, tc)
		}
	}
	return m
}

// empty: nothing worth keeping arrived.
func (a *accumulator) empty() bool {
	return a.content.Len() == 0 && len(a.extra) == 0 && len(a.details) == 0
}
