package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/store"
)

type settingJSON struct {
	Key             string  `json:"key"`
	Value           *string `json:"value"`
	Default         *string `json:"default"`
	RestartRequired bool    `json:"restart_required"`
}

func (g *gateway) settings(t *testing.T) map[string]settingJSON {
	t.Helper()
	var list struct {
		Data []settingJSON `json:"data"`
	}
	g.callJSON(t, "GET", "/api/settings", "", http.StatusOK, &list)
	out := map[string]settingJSON{}
	for _, s := range list.Data {
		out[s.Key] = s
	}
	return out
}

func TestSettings_Lifecycle(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))

	all := gw.settings(t)
	for _, key := range []string{"integrations.command", "serve.shutdown_timeout",
		"cloud.first_byte_timeout", "cloud.idle_timeout", "local.first_byte_timeout", "local.idle_timeout"} {
		if _, ok := all[key]; !ok {
			t.Errorf("GET /api/settings has no %s: %+v", key, all)
		}
	}
	if s := all["cloud.idle_timeout"]; s.Value != nil || s.Default == nil || *s.Default != "2m0s" || s.RestartRequired {
		t.Errorf("cloud.idle_timeout = %+v, want unset with default 2m0s, applied at once", s)
	}
	if s := all["integrations.command"]; s.Default != nil || !s.RestartRequired {
		t.Errorf("integrations.command = %+v, want no default and a restart", s)
	}

	var put settingJSON
	gw.callJSON(t, "PUT", "/api/settings/integrations.command", `{"value":"uv run llmhub-integrations"}`, http.StatusOK, &put)
	if put.Key != "integrations.command" || put.Value == nil || *put.Value != "uv run llmhub-integrations" || !put.RestartRequired {
		t.Errorf("PUT = %+v", put)
	}
	if v, ok, _ := gw.db.Setting(context.Background(), store.SettingIntegrationsCommand); !ok || v != "uv run llmhub-integrations" {
		t.Errorf("stored %q %v", v, ok)
	}

	// A provider timeout applies to the next request, without a restart.
	gw.callJSON(t, "PUT", "/api/settings/cloud.idle_timeout", `{"value":"7m"}`, http.StatusOK, nil)
	if got := entryOf(t, gw.srv, "fake").Conn.IdleTimeout; got != 7*time.Minute {
		t.Errorf("idle timeout after PUT = %v, want 7m", got)
	}
	if s := gw.settings(t)["cloud.idle_timeout"]; s.Value == nil || *s.Value != "7m" {
		t.Errorf("listed %+v", s)
	}

	var del settingJSON
	gw.callJSON(t, "DELETE", "/api/settings/cloud.idle_timeout", "", http.StatusOK, &del)
	if del.Value != nil || del.Default == nil || *del.Default != "2m0s" || del.RestartRequired {
		t.Errorf("DELETE = %+v, want the setting unset with its default", del)
	}
	if got := entryOf(t, gw.srv, "fake").Conn.IdleTimeout; got != 2*time.Minute {
		t.Errorf("idle timeout after DELETE = %v, want the default 2m", got)
	}
	if s := gw.settings(t)["cloud.idle_timeout"]; s.Value != nil {
		t.Errorf("after DELETE: %+v", s)
	}
	// Unsetting what is not set is not an error: the default applies either way.
	gw.callJSON(t, "DELETE", "/api/settings/cloud.idle_timeout", "", http.StatusOK, nil)
}

func TestSettings_Errors(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"unknown key", "PUT", "/api/settings/nope", `{"value":"1"}`},
		{"unset unknown key", "DELETE", "/api/settings/nope", ""},
		{"not a duration", "PUT", "/api/settings/local.idle_timeout", `{"value":"soon"}`},
		{"zero duration", "PUT", "/api/settings/serve.shutdown_timeout", `{"value":"0s"}`},
		{"negative duration", "PUT", "/api/settings/cloud.first_byte_timeout", `{"value":"-1m"}`},
		{"empty command", "PUT", "/api/settings/integrations.command", `{"value":"  "}`},
		{"no value", "PUT", "/api/settings/integrations.command", `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := gw.call(t, tt.method, tt.path, tt.body)
			wantError(t, resp, body, http.StatusBadRequest, "invalid_parameter")
		})
	}
}
