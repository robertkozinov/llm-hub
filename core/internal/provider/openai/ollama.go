package openai

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

// OllamaShow asks Ollama's own API (not the OpenAI-compatible one) about a model:
// the model catalog knows nothing of local models (ADR 5).
func (a *Adapter) OllamaShow(ctx context.Context, c provider.Conn, model string) (provider.ModelDetails, error) {
	c.BaseURL = strings.TrimSuffix(c.BaseURL, "/v1")
	var show struct {
		Capabilities []string       `json:"capabilities"`
		ModelInfo    map[string]any `json:"model_info"`
	}
	if err := a.fetch(ctx, c, http.MethodPost, "/api/show", map[string]string{"model": model}, &show); err != nil {
		return provider.ModelDetails{}, err
	}

	has := func(c string) *bool {
		v := slices.Contains(show.Capabilities, c)
		return &v
	}
	d := provider.ModelDetails{
		Chat:       *has("completion"),
		ToolCall:   has("tools"),
		Reasoning:  has("thinking"),
		Attachment: has("vision"),
	}
	// The key is "<architecture>.context_length": "llama.context_length", "qwen2.context_length".
	for k, v := range show.ModelInfo {
		if n, ok := v.(float64); ok && strings.HasSuffix(k, ".context_length") {
			ctxLen := int64(n)
			d.Context = &ctxLen
			break
		}
	}
	return d, nil
}
