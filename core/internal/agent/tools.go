package agent

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// maxToolName is OpenAI's limit on a function name; other providers allow no more.
const maxToolName = 64

// OpenAI allows only these characters in a function name.
var badToolNameChars = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// toolName is "<server>__<tool>" (decision 9) with characters the providers reject
// replaced by "_", cut to 64 characters.
func toolName(server, tool string) string {
	name := badToolNameChars.ReplaceAllString(server+"__"+tool, "_")
	return name[:min(len(name), maxToolName)]
}

// toolSet is the tools offered to the model in one turn, by the name the model sees.
type toolSet struct {
	defs   []llm.Tool
	byName map[string]store.AgentTool
}

// newToolSet skips a tool whose cut name repeats an earlier one: the model could not
// tell them apart. Denied tools are known by name but not offered.
func newToolSet(tools []store.AgentTool) toolSet {
	ts := toolSet{byName: map[string]store.AgentTool{}}
	for _, t := range tools {
		name := toolName(t.Server, t.Name)
		if _, dup := ts.byName[name]; dup {
			continue
		}
		ts.byName[name] = t
		if t.Permission == store.PermissionDeny {
			continue
		}
		params := t.InputSchema
		if !json.Valid(params) {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		ts.defs = append(ts.defs, llm.Tool{Type: "function", Function: llm.FunctionDef{
			Name: name, Description: t.Description, Parameters: params}})
	}
	return ts
}

// textContent is MCP content of one text part, for results the loop makes itself.
func textContent(s string) json.RawMessage {
	b, _ := json.Marshal([]map[string]string{{"type": "text", "text": s}})
	return b
}

// modelText is the tool message content for the model: the text parts joined, other
// parts (images, resources) as their JSON.
func modelText(content json.RawMessage) string {
	var parts []json.RawMessage
	if json.Unmarshal(content, &parts) != nil {
		return string(content)
	}
	texts := make([]string, 0, len(parts))
	for _, p := range parts {
		var t struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(p, &t) == nil && t.Type == "text" {
			texts = append(texts, t.Text)
		} else {
			texts = append(texts, string(p))
		}
	}
	return strings.Join(texts, "\n")
}
