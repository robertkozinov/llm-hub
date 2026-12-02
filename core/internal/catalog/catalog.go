// Package catalog is the model catalog from models.dev (MIT license, ADR 5): prices,
// limits and capabilities of models. It works offline from an embedded copy;
// llmhub models sync downloads a fresh one into the data directory.
package catalog

//go:generate go run ./gen

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// URL is where models.dev publishes the catalog.
const URL = "https://models.dev/api.json"

// FileName is the downloaded copy in the data directory and the embedded copy here.
const FileName = "models.dev.json"

//go:embed models.dev.json
var embedded []byte

// Info is what the gateway knows about a model. Pointer fields are nil when the catalog
// does not say: an unknown price is not a zero price.
type Info struct {
	Name           string
	Context        *int64
	Output         *int64
	InputPrice     *float64 // USD per 1M tokens
	OutputPrice    *float64
	CacheReadPrice *float64
	ToolCall       *bool
	Reasoning      *bool
	Attachment     *bool
	Chat           bool // produces text, unlike embedding, speech or image models
	Deprecated     bool
}

// Catalog is read-only after Parse and safe for concurrent use.
type Catalog struct {
	providers map[string]map[string]Info // provider code -> model id -> info
}

// raw is the shape of models.dev, shared by the full api.json and the trimmed copy.
// Only the fields the gateway uses are declared, so encoding a raw value trims it.
type rawProvider struct {
	Models map[string]rawModel `json:"models"`
}

type rawModel struct {
	Name       string         `json:"name,omitempty"`
	Limit      *rawLimit      `json:"limit,omitempty"`
	Cost       *rawCost       `json:"cost,omitempty"`
	ToolCall   *bool          `json:"tool_call,omitempty"`
	Reasoning  *bool          `json:"reasoning,omitempty"`
	Attachment *bool          `json:"attachment,omitempty"`
	Modalities *rawModalities `json:"modalities,omitempty"`
	Status     string         `json:"status,omitempty"`
}

type rawLimit struct {
	Context *int64 `json:"context,omitempty"`
	Output  *int64 `json:"output,omitempty"`
}

type rawCost struct {
	Input     *float64 `json:"input,omitempty"`
	Output    *float64 `json:"output,omitempty"`
	CacheRead *float64 `json:"cache_read,omitempty"`
}

type rawModalities struct {
	Output []string `json:"output,omitempty"`
}

func decode(data []byte) (map[string]rawProvider, error) {
	var raw map[string]rawProvider
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("model catalog: %w", err)
	}
	return raw, nil
}

func Parse(data []byte) (*Catalog, error) {
	raw, err := decode(data)
	if err != nil {
		return nil, err
	}
	c := &Catalog{providers: make(map[string]map[string]Info, len(raw))}
	for code, p := range raw {
		models := make(map[string]Info, len(p.Models))
		for id, m := range p.Models {
			models[id] = m.info()
		}
		c.providers[code] = models
	}
	return c, nil
}

func (m rawModel) info() Info {
	info := Info{
		Name:       m.Name,
		ToolCall:   m.ToolCall,
		Reasoning:  m.Reasoning,
		Attachment: m.Attachment,
		// A model without listed modalities is taken for a chat model: dropping a
		// chat model is worse than listing an odd one.
		Chat:       m.Modalities == nil || len(m.Modalities.Output) == 0 || slices.Contains(m.Modalities.Output, "text"),
		Deprecated: m.Status == "deprecated",
	}
	if m.Limit != nil {
		info.Context, info.Output = m.Limit.Context, m.Limit.Output
	}
	if m.Cost != nil {
		info.InputPrice, info.OutputPrice, info.CacheReadPrice = m.Cost.Input, m.Cost.Output, m.Cost.CacheRead
	}
	return info
}

// Load prefers the copy downloaded by models sync and falls back to the embedded one
// when there is none or it does not parse: a broken download must not break the gateway.
func Load(dataDir string) (*Catalog, error) {
	if data, err := os.ReadFile(filepath.Join(dataDir, FileName)); err == nil {
		if c, err := Parse(data); err == nil && len(c.providers) > 0 {
			return c, nil
		}
	}
	return Parse(embedded)
}

// Lookup finds a model only under the provider's own code: a proxy may rename a model
// or add its own margin, so a price found under another provider would be wrong (ADR 11).
func (c *Catalog) Lookup(provider, model string) (Info, bool) {
	models := c.providers[provider]
	if info, ok := models[model]; ok {
		return info, true
	}
	// Google's OpenAI-compatible model list names models "models/<id>".
	info, ok := models[strings.TrimPrefix(model, "models/")]
	return info, ok
}

// nonChat are name parts of models that do not chat, for models the catalog does not know.
var nonChat = []string{"embed", "whisper", "tts", "dall-e", "moderation", "rerank", "transcribe", "image", "davinci", "babbage"}

// IsChat tells whether the model belongs in the chat model list (ADR 5): by the
// catalog when it knows the model, by the name otherwise.
func (c *Catalog) IsChat(provider, model string) bool {
	if info, ok := c.Lookup(provider, model); ok {
		return info.Chat
	}
	name := strings.ToLower(model)
	return !slices.ContainsFunc(nonChat, func(part string) bool { return strings.Contains(name, part) })
}

// Trim keeps every provider and only the fields the gateway uses: from about 7 MB to
// about 2.5 MB. Every model goes on its own line, sorted, so that an update shows in
// git as a readable diff of the models that changed.
func Trim(full []byte) ([]byte, error) {
	raw, err := decode(full)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("{\n")
	codes := sortedKeys(raw)
	for i, code := range codes {
		fmt.Fprintf(&b, "%s: {\"models\": {\n", quote(code))
		models := raw[code].Models
		ids := sortedKeys(models)
		for j, id := range ids {
			m, err := json.Marshal(models[id])
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&b, "%s: %s%s\n", quote(id), m, comma(j, len(ids)))
		}
		fmt.Fprintf(&b, "}}%s\n", comma(i, len(codes)))
	}
	b.WriteString("}\n")
	return []byte(b.String()), nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func comma(i, n int) string {
	if i < n-1 {
		return ","
	}
	return ""
}
