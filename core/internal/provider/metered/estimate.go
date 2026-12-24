package metered

import (
	"encoding/json"
	"unicode"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// weight is a rough size of text in twentieths of a token. Small units let the pieces of
// a stream add up without rounding each of them.
//
// Tokenizers differ per model family and none of them sees hidden reasoning, so the
// estimate uses common averages instead of a tokenizer (ADR 18).
type weight int

const (
	perToken weight = 20

	asciiWeight  weight = 5  // 4 characters per token
	letterWeight weight = 8  // 2.5: Cyrillic, Greek, accented Latin, ...
	denseWeight  weight = 20 // 1: Chinese, Japanese, Korean, emoji and other symbols

	messageTokens  weight = 4 // role and separators around a message or a tool
	imageTokens    weight = 765
	lowImageTokens weight = 85 // "detail": "low"
)

// tokens rounds up: something sent is at least one token.
func (w weight) tokens() int { return int((w + perToken - 1) / perToken) }

func (w *weight) addText(s string) {
	for _, r := range s {
		switch {
		case r < 0x80:
			*w += asciiWeight
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			*w += denseWeight
		case unicode.IsLetter(r), unicode.IsMark(r):
			*w += letterWeight
		default:
			*w += denseWeight
		}
	}
}

func (w *weight) addContent(c llm.Content) {
	if c.Text != nil {
		w.addText(*c.Text)
	}
	for _, p := range c.Parts {
		w.addText(p.Text)
		if p.ImageURL != nil { // the URL may hold the whole image: its length says nothing
			if p.ImageURL.Detail == "low" {
				*w += lowImageTokens * perToken
			} else {
				*w += imageTokens * perToken
			}
		}
	}
}

func (w *weight) addToolCalls(calls []llm.ToolCall) {
	for _, c := range calls {
		if c.Function != nil {
			w.addText(c.Function.Name)
			w.addText(c.Function.Arguments)
		}
	}
}

// addAnswer adds a stream delta, visible reasoning included: it is billed as output.
func (w *weight) addAnswer(d *llm.Message) {
	w.addContent(d.Content)
	w.addToolCalls(d.ToolCalls)
	// Two names of the same text: our adapters and OpenRouter, DeepSeek and others.
	for _, k := range []string{"reasoning", "reasoning_content"} {
		var s string
		if raw, ok := d.Extra[k]; ok && json.Unmarshal(raw, &s) == nil && s != "" {
			w.addText(s)
			break
		}
	}
}

func promptTokens(req *llm.ChatRequest) int {
	var w weight
	for _, m := range req.Messages {
		w += messageTokens * perToken
		w.addText(m.Name)
		w.addContent(m.Content)
		w.addToolCalls(m.ToolCalls)
	}
	for _, t := range req.Tools {
		w += messageTokens * perToken
		w.addText(t.Function.Name)
		w.addText(t.Function.Description)
		w.addText(string(t.Function.Parameters))
	}
	w.addText(string(req.ResponseFormat))
	return w.tokens()
}
