package store

import (
	"context"
	"testing"
	"time"
)

func TestAddLog_CostAndReferences(t *testing.T) {
	db, _ := openTest(t)
	ctx := context.Background()
	addTestProviders(t, db)
	mustExec(t, db, `INSERT INTO model (provider_id, model_name, input_price, output_price, cache_read_price)
		VALUES (1, 'priced', 2, 8, 0.5), (1, 'unpriced', NULL, NULL, NULL), (1, 'no-cache-price', 2, 8, NULL)`)
	mustExec(t, db, `INSERT INTO gateway_token (name, hash, prefix, created_at) VALUES ('cursor', 'h', 'p', 0)`)

	now := time.UnixMilli(1_700_000_000_000)
	tokens := func(e LogEntry) LogEntry {
		e.CreatedAt, e.Provider, e.Status = now, "openai", 200
		e.PromptTokens, e.CompletionTokens = ptr[int64](1_000_000), ptr[int64](500_000)
		return e
	}
	entries := []LogEntry{
		tokens(LogEntry{Model: "priced", Client: "cursor", Token: "cursor"}),
		tokens(LogEntry{Model: "priced", Client: "llmhub", CachedTokens: 400_000}),
		tokens(LogEntry{Model: "no-cache-price", Client: "llmhub", CachedTokens: 400_000}),
		tokens(LogEntry{Model: "unpriced", Client: "llmhub"}),
		tokens(LogEntry{Model: "not-in-db", Client: "llmhub"}),
		{CreatedAt: now, Provider: "openai", Model: "priced", Client: "llmhub", Status: 502, ErrorCode: "provider_error"},
	}
	if err := db.AddLog(ctx, entries); err != nil {
		t.Fatal(err)
	}

	got, err := db.Log(ctx, LogQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(entries) {
		t.Fatalf("got %d rows, want %d", len(got), len(entries))
	}
	// Newest (largest id) first.
	wantCost := []*float64{nil, nil, nil, ptr(6.0), ptr(5.4), ptr(6.0)}
	for i, e := range got {
		w := wantCost[i]
		switch {
		case w == nil && e.CostUSD != nil, w != nil && (e.CostUSD == nil || *e.CostUSD-*w > 1e-9 || *w-*e.CostUSD > 1e-9):
			t.Errorf("row %d (%s): cost = %v, want %v", i, e.Model, deref(e.CostUSD), deref(w))
		}
	}
	if got[5].Token != "cursor" || got[5].Client != "cursor" {
		t.Errorf("token = %q client = %q, want cursor", got[5].Token, got[5].Client)
	}
	if !got[0].CreatedAt.Equal(now) || got[0].ErrorCode != "provider_error" || got[0].Status != 502 {
		t.Errorf("error row = %+v", got[0])
	}

	var withModel int
	if err := db.db.QueryRow(`SELECT count(model_id) FROM request_log`).Scan(&withModel); err != nil {
		t.Fatal(err)
	}
	if withModel != 5 {
		t.Errorf("rows with model_id = %d, want 5 (all but not-in-db)", withModel)
	}

	// A removed password keeps its rows.
	if err := db.RemoveToken(ctx, "cursor"); err != nil {
		t.Fatal(err)
	}
	got, err = db.Log(ctx, LogQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got[5].Client != "cursor" || got[5].Token != "" {
		t.Errorf("after token removal: client = %q token = %q, want cursor and empty", got[5].Client, got[5].Token)
	}
}

func deref(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestLog_SinceAndPaging(t *testing.T) {
	db, _ := openTest(t)
	ctx := context.Background()
	var entries []LogEntry
	for i := range 5 {
		entries = append(entries, LogEntry{CreatedAt: time.UnixMilli(int64(i) * 1000), Client: "llmhub", Status: 200})
	}
	if err := db.AddLog(ctx, entries); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		q       LogQuery
		wantIDs []int64
	}{
		{"all", LogQuery{Limit: 10}, []int64{5, 4, 3, 2, 1}},
		{"limit", LogQuery{Limit: 2}, []int64{5, 4}},
		{"since", LogQuery{Since: time.UnixMilli(3000), Limit: 10}, []int64{5, 4}},
		{"before", LogQuery{BeforeID: 4, Limit: 2}, []int64{3, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := db.Log(ctx, tt.q)
			if err != nil {
				t.Fatal(err)
			}
			var ids []int64
			for _, e := range got {
				ids = append(ids, e.ID)
			}
			if len(ids) != len(tt.wantIDs) {
				t.Fatalf("ids = %v, want %v", ids, tt.wantIDs)
			}
			for i := range ids {
				if ids[i] != tt.wantIDs[i] {
					t.Fatalf("ids = %v, want %v", ids, tt.wantIDs)
				}
			}
		})
	}
}

func TestLogSummary(t *testing.T) {
	db, _ := openTest(t)
	ctx := context.Background()
	addTestProviders(t, db)
	mustExec(t, db, `INSERT INTO model (provider_id, model_name, input_price, output_price) VALUES (1, 'a', 1, 1)`)
	now := time.Now()
	entries := []LogEntry{
		{CreatedAt: now, Provider: "openai", Model: "a", Client: "x", Status: 200, PromptTokens: ptr[int64](1e6), CompletionTokens: ptr[int64](0), LatencyMS: 100},
		{CreatedAt: now, Provider: "openai", Model: "a", Client: "y", Status: 200, PromptTokens: ptr[int64](1e6), CompletionTokens: ptr[int64](1e6), LatencyMS: 300},
		{CreatedAt: now, Provider: "openai", Model: "b", Client: "x", Status: 502, ErrorCode: "provider_error", LatencyMS: 50},
		{CreatedAt: now.Add(-48 * time.Hour), Provider: "proxy", Model: "c", Client: "x", Status: 200},
	}
	if err := db.AddLog(ctx, entries); err != nil {
		t.Fatal(err)
	}

	got, err := db.LogSummary(ctx, ByModel, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := []LogGroup{
		{Key: "openai/a", Requests: 2, PromptTokens: 2e6, CompletionTokens: 1e6, CostUSD: 3, AvgLatencyMS: 200},
		{Key: "openai/b", Requests: 1, Errors: 1, UnpricedRequests: 1, AvgLatencyMS: 50},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("group %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	byClient, err := db.LogSummary(ctx, ByClient, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(byClient) != 2 || byClient[0].Key != "y" || byClient[1].Key != "x" || byClient[1].Requests != 3 {
		t.Errorf("by client = %+v, want y (most expensive) then x with 3 requests", byClient)
	}

	if _, err := db.LogSummary(ctx, "nope", time.Time{}); err == nil {
		t.Error("unknown group accepted")
	}
}

func TestLogSummary_EstimatedCost(t *testing.T) {
	db, _ := openTest(t)
	ctx := context.Background()
	addTestProviders(t, db)
	mustExec(t, db, `INSERT INTO model (provider_id, model_name, input_price, output_price) VALUES (1, 'a', 1, 1)`)
	e := LogEntry{CreatedAt: time.Now(), Provider: "openai", Model: "a", Client: "x", Status: 200,
		PromptTokens: ptr[int64](2e6), CompletionTokens: ptr[int64](0)}
	cut := e
	cut.PromptTokens, cut.ErrorCode, cut.UsageEstimated = ptr[int64](1e6), "client_closed", true
	unpriced := cut
	unpriced.Model = "b"
	if err := db.AddLog(ctx, []LogEntry{e, cut, unpriced}); err != nil {
		t.Fatal(err)
	}

	got, err := db.LogSummary(ctx, ByProvider, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	want := LogGroup{Key: "openai", Requests: 3, Errors: 2, PromptTokens: 4e6, CostUSD: 3, EstimatedCostUSD: 1, UnpricedRequests: 1}
	if len(got) != 1 || got[0] != want {
		t.Errorf("summary = %+v, want %+v", got, want)
	}

	rows, err := db.Log(ctx, LogQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !rows[0].UsageEstimated || !rows[1].UsageEstimated || rows[2].UsageEstimated {
		t.Errorf("rows = %+v, want the two interrupted ones estimated", rows)
	}
}
