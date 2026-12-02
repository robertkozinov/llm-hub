package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/runfile"
)

func status(t *testing.T, addr, token string) int {
	t.Helper()
	req, _ := http.NewRequest("GET", "http://"+addr+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestTokens_AddListRemove(t *testing.T) {
	up := httptest.NewServer(modelsUpstream())
	t.Cleanup(up.Close)
	dir, keys := newDataDir(t, up.URL)
	r := start(t, serveOptions{DataDir: dir, Secrets: keys})

	out, err := llmhub(t, dir, "", "tokens", "add", "cursor")
	if err != nil {
		t.Fatalf("tokens add: %v\n%s", err, out)
	}
	password, _, _ := strings.Cut(out, "\n") // the first line, so that scripts can take it
	if !strings.HasPrefix(password, "llmhub_") || !strings.Contains(out, "will not be shown again") {
		t.Fatalf("tokens add printed:\n%s", out)
	}
	if got := status(t, r.addr, password); got != http.StatusOK {
		t.Errorf("new password: %d, want 200", got)
	}

	out, err = llmhub(t, dir, "", "tokens", "list")
	if err != nil || !strings.Contains(out, "cursor") || !strings.Contains(out, password[:12]) || strings.Contains(out, password) {
		t.Errorf("tokens list: %v\n%s", err, out)
	}

	if out, err := llmhub(t, dir, "", "tokens", "remove", "cursor"); err != nil || !strings.Contains(out, "cursor") {
		t.Fatalf("tokens remove: %v\n%s", err, out)
	}
	if got := status(t, r.addr, password); got != http.StatusUnauthorized {
		t.Errorf("removed password: %d, want 401", got)
	}
	if _, err := llmhub(t, dir, "", "tokens", "remove", "cursor"); err == nil || !strings.Contains(err.Error(), "no password") {
		t.Errorf("second remove: %v", err)
	}
}

func TestStatus(t *testing.T) {
	t.Run("running", func(t *testing.T) {
		dir, keys := newDataDir(t, "http://127.0.0.1:1")
		r := start(t, serveOptions{DataDir: dir, Secrets: keys})
		out, err := llmhub(t, dir, "", "status")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"running on http://" + r.addr + "/v1",
			dir,
			"fake", "key set",
			"openai", "no key", "llmhub keys add openai",
			"ollama", "local",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("status has no %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, r.token) || strings.Contains(out, testAPIKey) {
			t.Errorf("status leaks a secret:\n%s", out)
		}
	})

	for _, stale := range []bool{false, true} {
		name := map[bool]string{false: "not running", true: "serve.json left by a killed serve"}[stale]
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if stale {
				if err := runfile.Write(dir, runfile.Info{PID: 1, Port: freePort(t), Token: "t"}); err != nil {
					t.Fatal(err)
				}
			}
			out, err := llmhub(t, dir, "", "status")
			if err != nil || !strings.Contains(out, "not running") || !strings.Contains(out, "llmhub serve") || !strings.Contains(out, dir) {
				t.Errorf("status: %v\n%s", err, out)
			}
		})
	}
}
