package cli

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSettings_SetListUnset(t *testing.T) {
	up := httptest.NewServer(modelsUpstream())
	t.Cleanup(up.Close)
	dir, keys := newDataDir(t, up.URL)
	start(t, serveOptions{DataDir: dir, Secrets: keys})

	out, err := llmhub(t, dir, "", "settings", "list")
	if err != nil || !strings.Contains(out, "KEY") || !strings.Contains(out, "local.idle_timeout") ||
		!strings.Contains(out, "5m0s") || !strings.Contains(out, "integrations.command") {
		t.Fatalf("settings list: %v\n%s", err, out)
	}

	out, err = llmhub(t, dir, "", "settings", "set", "integrations.command", "uv run llmhub-integrations")
	if err != nil || !strings.Contains(out, "integrations.command") || !strings.Contains(out, "restart llmhub serve") {
		t.Errorf("set integrations.command: %v\n%s", err, out)
	}
	out, err = llmhub(t, dir, "", "settings", "set", "local.idle_timeout", "20m")
	if err != nil || strings.Contains(out, "restart") {
		t.Errorf("set local.idle_timeout: %v\n%s", err, out)
	}
	out, _ = llmhub(t, dir, "", "settings", "list")
	if !strings.Contains(out, "uv run llmhub-integrations") || !strings.Contains(out, "20m") {
		t.Errorf("list after set:\n%s", out)
	}

	out, err = llmhub(t, dir, "", "settings", "unset", "integrations.command")
	if err != nil || !strings.Contains(out, "restart llmhub serve") {
		t.Errorf("unset: %v\n%s", err, out)
	}
	if out, _ = llmhub(t, dir, "", "settings", "list"); strings.Contains(out, "uv run") {
		t.Errorf("list after unset:\n%s", out)
	}

	if _, err := llmhub(t, dir, "", "settings", "set", "local.idle_timeout", "soon"); err == nil || !strings.Contains(err.Error(), "positive duration") {
		t.Errorf("bad duration: %v", err)
	}
	if _, err := llmhub(t, dir, "", "settings", "set", "nope", "1"); err == nil || !strings.Contains(err.Error(), "unknown setting") {
		t.Errorf("unknown key: %v", err)
	}
}
