package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/runfile"
)

// llmhub runs the CLI as a user would, with stdin and the given data directory.
func llmhub(t *testing.T, dataDir, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := NewRootCmd()
	var out bytes.Buffer
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"--data-dir", dataDir}, args...))
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

// keyedUpstream accepts only key and lists two models.
func keyedUpstream(t *testing.T, key string) *httptest.Server {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"message":"bad key"}}`)
			return
		}
		io.WriteString(w, `{"object":"list","data":[{"id":"m1","object":"model"},{"id":"m2","object":"model"}]}`)
	}))
	t.Cleanup(up.Close)
	return up
}

func TestKeys_AddListRemove(t *testing.T) {
	const key = "sk-cli-secret"
	up := keyedUpstream(t, key)
	dir, keys := newDataDir(t, "http://127.0.0.1:1")
	start(t, serveOptions{DataDir: dir, Secrets: keys})

	out, err := llmhub(t, dir, key+"\n", "keys", "add", "proxy", "--base-url", up.URL, "--stdin")
	if err != nil || !strings.Contains(out, "proxy") || !strings.Contains(out, "2 models") {
		t.Fatalf("keys add: %v\n%s", err, out)
	}
	if strings.Contains(out, key) {
		t.Errorf("keys add prints the key:\n%s", out)
	}
	if got, err := keys.Get("proxy"); err != nil || got != key {
		t.Errorf("keychain has %q, %v", got, err)
	}

	out, err = llmhub(t, dir, "", "keys", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"proxy", "set", "openai", "missing", "ollama", "not needed"} {
		if !strings.Contains(out, want) {
			t.Errorf("keys list has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, key) {
		t.Errorf("keys list prints the key:\n%s", out)
	}

	if out, err := llmhub(t, dir, "", "keys", "remove", "proxy"); err != nil || !strings.Contains(out, "proxy") {
		t.Fatalf("keys remove: %v\n%s", err, out)
	}
	if _, err := keys.Get("proxy"); err == nil {
		t.Error("the key is still in the keychain")
	}
	if out, _ := llmhub(t, dir, "", "keys", "list"); strings.Contains(out, "proxy") {
		t.Errorf("proxy is still listed:\n%s", out)
	}
}

func TestKeys_Errors(t *testing.T) {
	up := keyedUpstream(t, "sk-good")
	dir, keys := newDataDir(t, "http://127.0.0.1:1")
	start(t, serveOptions{DataDir: dir, Secrets: keys})

	tests := []struct {
		name  string
		stdin string
		args  []string
		want  string
	}{
		{"rejected key", "sk-bad", []string{"keys", "add", "proxy", "--base-url", up.URL, "--stdin"}, "rejected"},
		{"empty key", "\n", []string{"keys", "add", "proxy", "--base-url", up.URL, "--stdin"}, "empty"},
		{"no terminal and no --stdin", "sk-good", []string{"keys", "add", "proxy", "--base-url", up.URL}, "--stdin"},
		{"unknown provider", "", []string{"keys", "remove", "nope"}, "unknown provider"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := llmhub(t, dir, tt.stdin, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestKeys_NotRunning(t *testing.T) {
	tests := []struct {
		name    string
		runFile bool // serve.json left by a killed serve
	}{
		{"no serve.json", false},
		{"stale serve.json", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.runFile {
				if err := runfile.Write(dir, runfile.Info{PID: 1, Port: freePort(t), Token: "t"}); err != nil {
					t.Fatal(err)
				}
			}
			_, err := llmhub(t, dir, "", "keys", "list")
			if err == nil || !strings.Contains(err.Error(), "not running") {
				t.Errorf("err = %v, want serve is not running", err)
			}
		})
	}
}
