package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
)

const keyedModels = `{"object":"list","data":[{"id":"m1","object":"model","created":1,"owned_by":"x"},{"id":"m2","object":"model","created":2,"owned_by":"x"}]}`

// keyedUpstream accepts only wantKey and records the last Authorization header it got.
type keyedUpstream struct {
	*httptest.Server
	mu      sync.Mutex
	lastKey string
}

func newKeyedUpstream(t *testing.T, wantKey string) *keyedUpstream {
	t.Helper()
	u := &keyedUpstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		u.mu.Lock()
		u.lastKey = got
		u.mu.Unlock()
		if wantKey != "" && got != wantKey {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"message":"Incorrect API key provided: `+got+`"}}`)
			return
		}
		if r.URL.Path == "/models" {
			io.WriteString(w, keyedModels)
			return
		}
		io.WriteString(w, okResponse)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *keyedUpstream) key() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.lastKey
}

// newAPIGateway is a gateway with the built-in providers and no others.
func newAPIGateway(t *testing.T) *gateway {
	t.Helper()
	db := openTestDB(t)
	if err := db.SyncBuiltin(context.Background(), provider.Builtin); err != nil {
		t.Fatal(err)
	}
	return startGateway(t, db, newTestSecrets(), nil)
}

func (g *gateway) providers(t *testing.T) map[string]providerView {
	t.Helper()
	resp, body := g.call(t, "GET", "/api/providers", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/providers: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Data []providerView `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	out := map[string]providerView{}
	for _, p := range list.Data {
		out[p.Code] = p
	}
	return out
}

func addBody(code, baseURL, key string, noCheck bool) string {
	b, _ := json.Marshal(map[string]any{"code": code, "base_url": baseURL, "api_key": key, "no_check": noCheck})
	return string(b)
}

func TestAddProvider(t *testing.T) {
	good := newKeyedUpstream(t, "sk-good")
	down := httptest.NewServer(replyJSON(500, `{"error":{"message":"down"}}`))
	t.Cleanup(down.Close)

	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
		wantModels int
	}{
		{"custom provider, checked", addBody("proxy", good.URL, "sk-good", false), 200, "", 2},
		{"built-in provider, not checked", addBody("groq", "", "gsk-any", true), 200, "", 0},
		{"custom without base_url", addBody("proxy", "", "sk-good", false), 400, "base_url_required", 0},
		{"built-in with base_url", addBody("groq", good.URL, "sk-good", true), 400, "base_url_not_allowed", 0},
		{"local built-in", addBody("ollama", "", "sk-good", true), 400, "provider_key_not_needed", 0},
		{"bad code", addBody("Open/AI", good.URL, "sk-good", false), 400, "invalid_provider_code", 0},
		{"bad base_url", addBody("proxy", "proxy.example", "sk-good", false), 400, "invalid_base_url", 0},
		{"empty key", addBody("proxy", good.URL, "", false), 400, "api_key_required", 0},
		{"key rejected", addBody("proxy", good.URL, "sk-bad", false), 400, "provider_key_rejected", 0},
		{"provider down", addBody("proxy", down.URL, "sk-good", false), 502, "provider_error", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gw := newAPIGateway(t)
			resp, body := gw.call(t, "POST", "/api/providers", tt.body)
			if tt.wantStatus != http.StatusOK {
				wantError(t, resp, body, tt.wantStatus, tt.wantCode)
				if _, err := gw.keys.Get("proxy"); !errors.Is(err, secrets.ErrNotFound) {
					t.Error("a key was saved although the request failed")
				}
				if _, ok := gw.providers(t)["proxy"]; ok {
					t.Error("the provider was saved although the request failed")
				}
				return
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d: %s", resp.StatusCode, body)
			}
			var got struct {
				Code   string `json:"code"`
				Models int    `json:"models"`
			}
			json.Unmarshal(body, &got)
			if got.Models != tt.wantModels {
				t.Errorf("models = %d, want %d", got.Models, tt.wantModels)
			}
			if p := gw.providers(t)[got.Code]; p.Key != "set" || p.Kind != provider.KindCloud || p.Models != tt.wantModels {
				t.Errorf("listed as %+v", p)
			}
		})
	}
}

// The new key is used by the very next request, without a restart.
func TestAddProvider_Upsert(t *testing.T) {
	up := newKeyedUpstream(t, "")
	gw := newAPIGateway(t)
	for _, key := range []string{"sk-first", "sk-second"} {
		resp, body := gw.call(t, "POST", "/api/providers", addBody("proxy", up.URL, key, false))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("add %s: %d %s", key, resp.StatusCode, body)
		}
		resp, body = gw.call(t, "POST", "/v1/chat/completions", `{"model":"proxy/m1","messages":[]}`)
		if resp.StatusCode != http.StatusOK || up.key() != key {
			t.Errorf("chat after add %s: status %d, provider got key %q", key, resp.StatusCode, up.key())
		}
	}
	// Without base_url the existing custom provider keeps its address.
	resp, body := gw.call(t, "POST", "/api/providers", addBody("proxy", "", "sk-third", false))
	if resp.StatusCode != http.StatusOK || up.key() != "sk-third" {
		t.Errorf("add without base_url: %d %s, key %q", resp.StatusCode, body, up.key())
	}
}

func TestAddProvider_KeychainFails(t *testing.T) {
	up := newKeyedUpstream(t, "sk-good")
	gw := newAPIGateway(t)
	gw.keys.fail(nil, errors.New("keychain: save proxy: exit status 51"), nil)

	resp, body := gw.call(t, "POST", "/api/providers", addBody("proxy", up.URL, "sk-good", false))
	e := wantError(t, resp, body, http.StatusServiceUnavailable, "secret_store_unavailable")
	if strings.Contains(e.Error.Message, "exit status") {
		t.Errorf("message %q leaks keychain details", e.Error.Message)
	}
	gw.keys.fail(nil, nil, nil)
	if _, ok := gw.providers(t)["proxy"]; ok {
		t.Error("the provider is in the database although the key was not saved")
	}
}

// If the database write fails after the key went to the keychain, the key is taken back.
func TestAddProvider_DBFails(t *testing.T) {
	gw := newAPIGateway(t)
	// The database breaks while the key is being checked: after the request was
	// validated, before the provider is written.
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gw.db.Close()
		io.WriteString(w, keyedModels)
	}))
	t.Cleanup(up.Close)

	resp, body := gw.call(t, "POST", "/api/providers", addBody("proxy", up.URL, "sk-good", false))
	wantError(t, resp, body, http.StatusInternalServerError, "internal_error")
	if _, err := gw.keys.Get("proxy"); !errors.Is(err, secrets.ErrNotFound) {
		t.Errorf("the key stayed in the keychain: %v", err)
	}
}

func TestRemoveProvider(t *testing.T) {
	up := newKeyedUpstream(t, "")
	tests := []struct {
		name       string
		code       string
		keychain   error // the keychain error on Delete
		wantStatus int
		wantCode   string
		wantListed bool // still in GET /api/providers
	}{
		{"built-in", "groq", nil, 204, "", true},
		{"custom", "proxy", nil, 204, "", false},
		{"key already gone from the keychain", "proxy", secrets.ErrNotFound, 204, "", false},
		{"keychain fails", "proxy", errors.New("keychain: delete proxy: exit status 51"), 503, "secret_store_unavailable", true},
		{"unknown provider", "nope", nil, 404, "provider_not_found", false},
		{"local built-in", "ollama", nil, 400, "provider_key_not_needed", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gw := newAPIGateway(t)
			for _, b := range []string{addBody("groq", "", "gsk-1", true), addBody("proxy", up.URL, "sk-1", false)} {
				if resp, body := gw.call(t, "POST", "/api/providers", b); resp.StatusCode != 200 {
					t.Fatalf("add: %d %s", resp.StatusCode, body)
				}
			}
			gw.keys.fail(nil, nil, tt.keychain)

			resp, body := gw.call(t, "DELETE", "/api/providers/"+tt.code, "")
			if tt.wantStatus != http.StatusNoContent {
				wantError(t, resp, body, tt.wantStatus, tt.wantCode)
			} else if resp.StatusCode != http.StatusNoContent {
				t.Fatalf("status %d: %s", resp.StatusCode, body)
			}
			gw.keys.fail(nil, nil, nil)

			p, listed := gw.providers(t)[tt.code]
			if listed != tt.wantListed {
				t.Errorf("listed = %v, want %v (%+v)", listed, tt.wantListed, p)
			}
			if tt.wantStatus == http.StatusNoContent && listed && p.Key != "missing" {
				t.Errorf("key = %q after remove, want missing", p.Key)
			}
			if tt.wantStatus == http.StatusServiceUnavailable && p.Key != "set" {
				t.Errorf("key = %q, want the provider untouched", p.Key)
			}
		})
	}
}

func TestProviders_List(t *testing.T) {
	gw := newAPIGateway(t)
	ps := gw.providers(t)
	for code, want := range map[string]providerView{
		"openai": {Code: "openai", Name: "OpenAI", Kind: provider.KindCloud, BaseURL: "https://api.openai.com/v1", Builtin: true, Key: "missing"},
		"ollama": {Code: "ollama", Name: "Ollama", Kind: provider.KindLocal, BaseURL: "http://127.0.0.1:11434/v1", Builtin: true, Key: "not_needed"},
	} {
		if ps[code] != want {
			t.Errorf("%s = %+v, want %+v", code, ps[code], want)
		}
	}
}

// The key never comes back: not in /api answers, not in errors that quote it, not in the log.
func TestProviders_NoKeyLeak(t *testing.T) {
	const key = "sk-very-secret-key"
	up := newKeyedUpstream(t, "sk-other") // answers 401 quoting the key it got
	gw := newAPIGateway(t)

	_, body := gw.call(t, "POST", "/api/providers", addBody("proxy", up.URL, key, false))
	if strings.Contains(string(body), key) {
		t.Errorf("error answer leaks the key: %s", body)
	}
	gw.call(t, "POST", "/api/providers", addBody("groq", "", key, true))
	_, list := gw.call(t, "GET", "/api/providers", "")
	if strings.Contains(string(list), key) {
		t.Errorf("list leaks the key: %s", list)
	}
	if logs := gw.logs.String(); strings.Contains(logs, key) {
		t.Errorf("log leaks the key:\n%s", logs)
	}
}

// Changes from many clients at once all land, and the snapshot matches the database.
func TestAddProvider_Concurrent(t *testing.T) {
	up := newKeyedUpstream(t, "")
	gw := newAPIGateway(t)
	codes := []string{"p1", "p2", "p3", "p4", "p5", "p6", "p7", "p8"}
	var wg sync.WaitGroup
	for _, code := range codes {
		wg.Go(func() {
			if resp, body := gw.call(t, "POST", "/api/providers", addBody(code, up.URL, "sk-"+code, false)); resp.StatusCode != 200 {
				t.Errorf("add %s: %d %s", code, resp.StatusCode, body)
			}
		})
	}
	wg.Wait()
	for _, code := range codes {
		resp, body := gw.call(t, "POST", "/v1/chat/completions", `{"model":"`+code+`/m1","messages":[]}`)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s is not routed: %d %s", code, resp.StatusCode, body)
		}
	}
}

// keys add for a local provider is not an error the user has to fix: the message says
// the provider already works.
func TestLocalProviderNeedsNoKey(t *testing.T) {
	gw := newAPIGateway(t)
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"add ollama", "POST", "/api/providers", addBody("ollama", "", "sk-1", true)},
		{"add lmstudio", "POST", "/api/providers", addBody("lmstudio", "", "sk-1", true)},
		{"remove lmstudio", "DELETE", "/api/providers/lmstudio", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := gw.call(t, tt.method, tt.path, tt.body)
			e := wantError(t, resp, body, http.StatusBadRequest, "provider_key_not_needed")
			var b struct{ Code string }
			json.Unmarshal([]byte(tt.body), &b)
			code := cmp.Or(b.Code, "lmstudio")
			if want := "already available as " + code + "/<model>"; !strings.Contains(e.Error.Message, want) {
				t.Errorf("message %q does not say %q", e.Error.Message, want)
			}
		})
	}
}
