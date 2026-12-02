package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/router"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

func ptr[T any](v T) *T { return &v }

func entryOf(t *testing.T, s *Server, code string) router.Entry {
	t.Helper()
	for _, e := range s.state.Load().router.Entries() {
		if e.Conn.Code == code {
			return e
		}
	}
	t.Fatalf("provider %s is not in the snapshot", code)
	return router.Entry{}
}

// The provider's own value wins, then the general setting for its kind, then the default for its kind.
func TestSnapshot_Timeouts(t *testing.T) {
	tests := []struct {
		name          string
		kind          string
		own           *time.Duration
		setting       string // "" — no general setting for the kind
		wantFirstByte time.Duration
		wantIdle      time.Duration
	}{
		{"cloud default", provider.KindCloud, nil, "", defaults.CloudFirstByteTimeout, defaults.CloudIdleTimeout},
		{"local default", provider.KindLocal, nil, "", defaults.LocalFirstByteTimeout, defaults.LocalIdleTimeout},
		{"general setting", provider.KindLocal, nil, "20m", 20 * time.Minute, 20 * time.Minute},
		{"own value wins", provider.KindLocal, ptr(time.Minute), "20m", time.Minute, time.Minute},
		{"broken setting falls back to the default", provider.KindCloud, nil, "soon", defaults.CloudFirstByteTimeout, defaults.CloudIdleTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			db := openTestDB(t)
			saveProvider(t, db, store.Provider{
				Code: "p", Name: "p", Kind: tt.kind, BaseURL: "http://127.0.0.1:1", KeychainRef: "p",
				FirstByteTimeout: tt.own, IdleTimeout: tt.own,
			})
			if tt.setting != "" {
				firstByte, idle := store.TimeoutSettings(tt.kind)
				for _, key := range []string{firstByte, idle} {
					if err := db.SetSetting(ctx, key, tt.setting); err != nil {
						t.Fatal(err)
					}
				}
			}
			gw := startGateway(t, db, newTestSecrets(), nil)

			c := entryOf(t, gw.srv, "p").Conn
			if c.FirstByteTimeout != tt.wantFirstByte || c.IdleTimeout != tt.wantIdle {
				t.Errorf("timeouts = %v / %v, want %v / %v", c.FirstByteTimeout, c.IdleTimeout, tt.wantFirstByte, tt.wantIdle)
			}
		})
	}
}

func TestSnapshot_Providers(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	keys := newTestSecrets()
	keys.Set("withkey", "sk-1")
	saveProvider(t, db, store.Provider{Code: "withkey", Name: "w", Kind: provider.KindCloud, BaseURL: "http://127.0.0.1:1", KeychainRef: "withkey"})
	saveProvider(t, db, store.Provider{Code: "gone", Name: "g", Kind: provider.KindCloud, BaseURL: "http://127.0.0.1:1", KeychainRef: "gone"})
	if err := db.RemoveProvider(ctx, "gone"); err != nil { // a custom provider kept for its history
		t.Fatal(err)
	}
	if err := db.SyncBuiltin(ctx, provider.Builtin); err != nil {
		t.Fatal(err)
	}
	gw := startGateway(t, db, keys, nil)

	if e := entryOf(t, gw.srv, "withkey"); e.KeyErr != nil || e.Conn.APIKey != "sk-1" {
		t.Errorf("withkey = %+v", e)
	}
	if e := entryOf(t, gw.srv, "openai"); e.KeyError() == nil || e.KeyError().Code != "provider_key_missing" {
		t.Errorf("openai without a key = %+v, want provider_key_missing", e)
	}
	if e := entryOf(t, gw.srv, "ollama"); e.KeyError() != nil {
		t.Errorf("ollama = %+v, want usable without a key", e)
	}
	resp, body := gw.call(t, "POST", "/v1/chat/completions", `{"model":"gone/m","messages":[]}`)
	wantError(t, resp, body, http.StatusNotFound, "model_not_found")
}

// The service password opens everything; a gateway password from tokens add opens /v1 only.
func TestAuth_Passwords(t *testing.T) {
	gw := newGateway(t, replyJSON(200, modelsResponse))
	const userToken = "llmhub_user-password-for-tests"
	if err := gw.db.AddToken(context.Background(), "sdk", sha256.Sum256([]byte(userToken)), "llmhub_user"); err != nil {
		t.Fatal(err)
	}
	if err := gw.srv.change(context.Background(), func() error { return nil }); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		token      string
		path       string
		wantStatus int
	}{
		{"service on /v1", testToken, "/v1/models", http.StatusOK},
		{"service on /api", testToken, "/api/status", http.StatusOK},
		{"user on /v1", userToken, "/v1/models", http.StatusOK},
		{"user on /api", userToken, "/api/status", http.StatusForbidden},
		{"wrong on /api", "llmhub_wrong", "/api/status", http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := gw.callWith(t, "GET", tt.path, "", map[string]string{"Authorization": "Bearer " + tt.token})
			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d; body %s", resp.StatusCode, tt.wantStatus, body)
			}
			if tt.wantStatus == http.StatusForbidden {
				wantError(t, resp, body, http.StatusForbidden, "forbidden")
			}
		})
	}
}

// Changes are serialized with the snapshot rebuild: the last snapshot always matches the database.
func TestChange_Concurrent(t *testing.T) {
	gw := newGateway(t, replyJSON(200, modelsResponse))
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			err := gw.srv.change(ctx, func() error {
				return gw.db.AddToken(ctx, fmt.Sprint("t", i), sha256.Sum256([]byte(fmt.Sprint("p", i))), "x")
			})
			if err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() { gw.call(t, "GET", "/v1/models", "") })
	}
	wg.Wait()

	if n := len(gw.srv.state.Load().tokens); n != 20 {
		t.Errorf("snapshot has %d passwords, want 20", n)
	}
}

func TestChange_ErrorLeavesSnapshot(t *testing.T) {
	gw := newGateway(t, replyJSON(200, modelsResponse))
	before := gw.srv.state.Load()
	err := gw.srv.change(context.Background(), func() error { return errors.New("boom") })
	if err == nil || gw.srv.state.Load() != before {
		t.Errorf("err = %v; snapshot replaced after a failed change", err)
	}
}

// A stream started before the key is removed finishes with the old snapshot;
// the next request already sees the new one.
func TestOldSnapshotFinishesStream(t *testing.T) {
	release := make(chan struct{})
	gw := newGateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if got := r.Header.Get("Authorization"); got != "Bearer "+testAPIKey {
			t.Errorf("provider got Authorization %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+chunk(0, "he")+"\n\n")
		w.(http.Flusher).Flush()
		<-release
		io.WriteString(w, "data: "+chunk(0, "llo")+"\n\ndata: [DONE]\n\n")
	}))

	req, _ := http.NewRequest("POST", gw.url+"/v1/chat/completions", strings.NewReader(streamBody))
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	ctx := context.Background()
	err = gw.srv.change(ctx, func() error {
		if err := gw.keys.Delete("fake"); err != nil {
			return err
		}
		return gw.db.RemoveProvider(ctx, "fake")
	})
	if err != nil {
		t.Fatal(err)
	}
	close(release)

	raw, _ := io.ReadAll(resp.Body)
	if !strings.HasSuffix(string(raw), "data: [DONE]\n\n") {
		t.Errorf("stream was cut after the key was removed:\n%s", raw)
	}
	next, body := gw.call(t, "POST", "/v1/chat/completions", chatBody)
	wantError(t, next, body, http.StatusNotFound, "model_not_found") // a removed custom provider is gone
}
