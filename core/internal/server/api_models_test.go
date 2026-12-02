package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/catalog"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

func (g *gateway) models(t *testing.T, query string) map[string]modelView {
	t.Helper()
	resp, body := g.call(t, "GET", "/api/models"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/models: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Data []modelView `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	out := map[string]modelView{}
	for _, m := range list.Data {
		out[m.ID] = m
	}
	return out
}

type syncResult struct {
	Catalog struct {
		Updated bool   `json:"updated"`
		Warning string `json:"warning"`
	} `json:"catalog"`
	Providers []struct {
		Code   string `json:"code"`
		Models int    `json:"models"`
		Error  string `json:"error"`
	} `json:"providers"`
}

func modelsList(ids ...string) string {
	var data []string
	for _, id := range ids {
		data = append(data, `{"id":"`+id+`","object":"model"}`)
	}
	return `{"object":"list","data":[` + strings.Join(data, ",") + `]}`
}

// Sync keeps chat models only and takes prices and limits from the catalog,
// for the provider's own code only.
func TestModelsSync_Annotates(t *testing.T) {
	gw := newGateway(t, replyJSON(200, modelsList("m1", "emb", "text-embedding-3-large", "brand-new")))
	var res syncResult
	json.Unmarshal(gw.sync(t, `{}`), &res)
	if len(res.Providers) != 1 || res.Providers[0].Models != 2 || res.Providers[0].Error != "" {
		t.Fatalf("sync = %+v", res)
	}

	ms := gw.models(t, "")
	if len(ms) != 2 {
		t.Fatalf("models = %+v, want m1 and brand-new", ms)
	}
	m1 := ms["fake/m1"]
	if m1.DisplayName != "Model One" || *m1.ContextLength != 1000 || *m1.InputPrice != 1.5 || !*m1.ToolCall {
		t.Errorf("m1 = %+v", m1)
	}
	if nm := ms["fake/brand-new"]; nm.InputPrice != nil || nm.ContextLength != nil {
		t.Errorf("a model the catalog does not know must have an unknown price, got %+v", nm)
	}
}

// A model that is gone at the provider disappears from the lists but stays in the
// database for history, and comes back if the provider lists it again.
func TestModelsSync_GoneModel(t *testing.T) {
	list := modelsList("m1", "m2")
	gw := newGateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, list)
	}))
	gw.sync(t, `{}`)
	list = modelsList("m1")
	gw.sync(t, `{}`)

	_, body := gw.call(t, "GET", "/v1/models", "")
	if strings.Contains(string(body), "fake/m2") {
		t.Errorf("a gone model is still listed: %s", body)
	}
	resp, _ := gw.call(t, "POST", "/v1/chat/completions", `{"model":"fake/m2","messages":[]}`)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a request to a model gone from the list still goes to the provider, got %d", resp.StatusCode)
	}
}

func TestModelsSync_Errors(t *testing.T) {
	gw := newGateway(t, replyJSON(200, modelsList("m1")), replyJSON(500, `{"error":{"message":"down"}}`))
	if err := gw.db.SyncBuiltin(context.Background(), provider.Builtin); err != nil {
		t.Fatal(err)
	}
	gw.srv.change(context.Background(), func() error { return nil })

	var res syncResult
	json.Unmarshal(gw.sync(t, `{}`), &res)
	errs := map[string]string{}
	for _, p := range res.Providers {
		errs[p.Code] = p.Error
	}
	if errs["fake"] != "" || !strings.Contains(errs["fake2"], "down") {
		t.Errorf("results = %+v; one failing provider must not stop the others", res.Providers)
	}
	if _, asked := errs["openai"]; asked {
		t.Error("a cloud provider without a key was asked")
	}

	resp, body := gw.call(t, "POST", "/api/models/sync", `{"provider":"openai"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "llmhub keys add openai") {
		t.Errorf("sync of a provider without a key: %d %s", resp.StatusCode, body)
	}
	resp, body = gw.call(t, "POST", "/api/models/sync", `{"provider":"nope"}`)
	wantError(t, resp, body, http.StatusNotFound, "provider_not_found")
}

// models sync updates the catalog first; if that fails, it warns and goes on with the old one.
func TestModelsSync_Catalog(t *testing.T) {
	fresh, _ := catalog.Parse([]byte(`{"fake":{"models":{"m1":{"name":"Model One v2","cost":{"input":9}}}}}`))
	tests := []struct {
		name        string
		update      func(context.Context) (*catalog.Catalog, error)
		wantUpdated bool
		wantPrice   float64
	}{
		{"updated", func(context.Context) (*catalog.Catalog, error) { return fresh, nil }, true, 9},
		{"offline", func(context.Context) (*catalog.Catalog, error) { return nil, errors.New("no network") }, false, 1.5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gw := newGatewayWith(t, func(d *Deps) { d.UpdateCatalog = tt.update }, replyJSON(200, modelsList("m1")))
			var res syncResult
			json.Unmarshal(gw.sync(t, `{}`), &res)
			if res.Catalog.Updated != tt.wantUpdated || (!tt.wantUpdated && res.Catalog.Warning == "") {
				t.Errorf("catalog = %+v", res.Catalog)
			}
			if m := gw.models(t, "")["fake/m1"]; m.InputPrice == nil || *m.InputPrice != tt.wantPrice {
				t.Errorf("m1 = %+v, want price %v", m, tt.wantPrice)
			}
		})
	}
}

// Ollama's models are described by Ollama itself; the catalog knows nothing of them.
func TestModelsSync_Ollama(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, modelsList("llama3.2", "nomic-embed-text"))
		case "/api/show":
			var b struct{ Model string }
			json.NewDecoder(r.Body).Decode(&b)
			if b.Model == "llama3.2" {
				io.WriteString(w, `{"capabilities":["completion","tools"],"model_info":{"llama.context_length":131072}}`)
			} else {
				io.WriteString(w, `{"capabilities":["embedding"]}`)
			}
		}
	}))
	t.Cleanup(up.Close)
	db := openTestDB(t)
	if err := db.SyncBuiltin(context.Background(), provider.Builtin); err != nil {
		t.Fatal(err)
	}
	ollama, _ := db.Provider(context.Background(), "ollama")
	ollama.BaseURL = up.URL + "/v1"
	saveProvider(t, db, ollama)
	gw := startGateway(t, db, newTestSecrets(), nil)

	gw.sync(t, `{"provider":"ollama"}`)
	ms := gw.models(t, "?provider=ollama")
	m, ok := ms["ollama/llama3.2"]
	if len(ms) != 1 || !ok || *m.ContextLength != 131072 || !*m.ToolCall || *m.Attachment {
		t.Errorf("ollama models = %+v", ms)
	}
}

// keys add fills the models from the same answer that checked the key, marked by the catalog.
func TestAddProvider_FillsModels(t *testing.T) {
	up := httptest.NewServer(replyJSON(200, modelsList("m1", "emb")))
	t.Cleanup(up.Close)
	gw := startGateway(t, openTestDB(t), newTestSecrets(), nil)
	resp, body := gw.call(t, "POST", "/api/providers", addBody("fake", up.URL, "sk-1", false))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"models":1`) {
		t.Fatalf("add: %d %s", resp.StatusCode, body)
	}
	if m := gw.models(t, "")["fake/m1"]; m.InputPrice == nil || *m.InputPrice != 1.5 {
		t.Errorf("m1 = %+v, want the catalog price", m)
	}
}
