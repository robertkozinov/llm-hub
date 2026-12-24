package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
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
	if err != nil || !strings.Contains(out, "PROVIDER") || !strings.Contains(out, "fake") || !strings.Contains(out, "Total cost: -") {
		t.Errorf("log --by provider: %v\n%s", err, out)
	}
	if _, err := llmhub(t, dir, "", "log", "--by", "day"); err == nil || !strings.Contains(err.Error(), "model, provider or client") {
		t.Errorf("log --by day: %v", err)
	}
}

func TestPrintSummaryCost(t *testing.T) {
	type group = struct {
		cost               float64
		requests, unpriced int64
	}
	tests := []struct {
		name      string
		groups    []group
		wantCells []string
		wantTotal string
		wantNote  string
	}{
		{"all priced", []group{{0.5, 2, 0}}, []string{"$0.5000 "}, "Total cost: $0.5000\n", ""},
		{"none priced", []group{{0, 3, 3}}, []string{"  -  "}, "Total cost: -\n", "- no request has a known price"},
		{"some priced", []group{{0.25, 3, 1}}, []string{"$0.2500*"}, "Total cost: $0.2500*\n", "* some requests have no known price"},
		{"priced and unpriced rows", []group{{0.25, 1, 0}, {0, 2, 2}}, []string{"$0.2500 ", "  -  "},
			"Total cost: $0.2500*\n", "- no request has a known price"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var res summaryResponse
			res.By = "model"
			for i, g := range tt.groups {
				res.Data = append(res.Data, summaryRow{Key: "p/m" + strconv.Itoa(i), Requests: g.requests,
					CostUSD: g.cost, UnpricedRequests: g.unpriced})
			}
			var b strings.Builder
			if err := printSummary(&b, res); err != nil {
				t.Fatal(err)
			}
			out := b.String()
			for _, c := range tt.wantCells {
				if !strings.Contains(out, c) {
					t.Errorf("want cell %q in:\n%s", c, out)
				}
			}
			if strings.Contains(out, "$0.0000") {
				t.Errorf("unpriced cost shown as zero:\n%s", out)
			}
			if !strings.Contains(out, tt.wantTotal) {
				t.Errorf("want %q in:\n%s", tt.wantTotal, out)
			}
			if tt.wantNote == "" && strings.Contains(out, "known price") || !strings.Contains(out, tt.wantNote) {
				t.Errorf("want note %q in:\n%s", tt.wantNote, out)
			}
		})
	}
}

func TestPrintLog_Estimated(t *testing.T) {
	var res logResponse
	err := json.Unmarshal([]byte(`{"data":[
		{"provider":"p","model":"exact","prompt_tokens":10,"completion_tokens":20,"cost_usd":0.5},
		{"provider":"p","model":"cut","prompt_tokens":11,"completion_tokens":21,"cost_usd":0.25,"usage_estimated":true},
		{"provider":"p","model":"unpriced","prompt_tokens":12,"completion_tokens":22,"usage_estimated":true}]}`), &res)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := printLog(&b, res); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{" 10/20 ", " $0.5000 ", " ~11/21 ", " ~$0.2500 ", " ~12/22 ", " ? "} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("want %q in:\n%s", want, b.String())
		}
	}
}

func TestPrintSummary_Estimated(t *testing.T) {
	res := summaryResponse{By: "model", Data: []summaryRow{
		{Key: "p/a", Requests: 100, CostUSD: 2.3, EstimatedCostUSD: 0.3},
		{Key: "p/b", Requests: 2, CostUSD: 1, UnpricedRequests: 1},
	}}
	var b strings.Builder
	if err := printSummary(&b, res); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{" ~$2.3000 ", " $1.0000* ", "Total cost: ~$3.3000*\n", "~ $0.3000 of it is an estimate"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("want %q in:\n%s", want, b.String())
		}
	}
}
