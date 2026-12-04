package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLog(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, `{"id":"c1","object":"chat.completion","created":1,"model":"m1","choices":[],`+
			`"usage":{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}}`)
	}))
	t.Cleanup(up.Close)
	dir, keys := newDataDir(t, up.URL)
	r := start(t, serveOptions{DataDir: dir, Secrets: keys})

	if out, _ := llmhub(t, dir, "", "log"); !strings.Contains(out, "No requests yet") {
		t.Errorf("empty log:\n%s", out)
	}
	req, _ := http.NewRequest("POST", "http://"+r.addr+"/v1/chat/completions", strings.NewReader(`{"model":"fake/m1","messages":[]}`))
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	var out string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if out, err = llmhub(t, dir, "", "log", "--since", "1h"); err == nil && strings.Contains(out, "fake/m1") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(out, "fake/m1") || !strings.Contains(out, "llmhub") || !strings.Contains(out, "10/20") || !strings.Contains(out, "?") {
		t.Errorf("log:\n%s", out)
	}

	out, err = llmhub(t, dir, "", "log", "--by", "provider")
	if err != nil || !strings.Contains(out, "PROVIDER") || !strings.Contains(out, "fake") || !strings.Contains(out, "not counted") {
		t.Errorf("log --by provider: %v\n%s", err, out)
	}
	if _, err := llmhub(t, dir, "", "log", "--by", "day"); err == nil || !strings.Contains(err.Error(), "model, provider or client") {
		t.Errorf("log --by day: %v", err)
	}
}
