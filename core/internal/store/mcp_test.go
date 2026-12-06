package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

func addTestServer(t *testing.T, db *DB, name string) {
	t.Helper()
	err := db.AddMCPServer(context.Background(), MCPServer{Name: name, Transport: "stdio", CommandOrURL: "npx srv"})
	if err != nil {
		t.Fatal(err)
	}
}

func toolPermissions(t *testing.T, db *DB, server string) map[string]string {
	t.Helper()
	tools, err := db.MCPTools(context.Background(), server)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, tool := range tools {
		out[tool.Name] = tool.Permission
	}
	return out
}

// Rule 6: same name keeps the permission, new is ask, missing is unavailable but kept.
func TestSyncMCPTools_KeepsPermissions(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	addTestServer(t, db, "gh")
	if err := db.SyncMCPTools(ctx, "gh", []MCPTool{{Name: "a"}, {Name: "b"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetToolPermission(ctx, "gh", "a", PermissionAllow); err != nil {
		t.Fatal(err)
	}
	if err := db.SetToolPermission(ctx, "gh", "b", PermissionDeny); err != nil {
		t.Fatal(err)
	}

	err := db.SyncMCPTools(ctx, "gh", []MCPTool{{Name: "a", Description: "new"}, {Name: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	got := toolPermissions(t, db, "gh")
	want := map[string]string{"a": PermissionAllow, "c": PermissionAsk}
	if len(got) != len(want) || got["a"] != want["a"] || got["c"] != want["c"] {
		t.Errorf("tools = %v, want %v", got, want)
	}
	var n int
	db.db.QueryRow(`SELECT count(*) FROM mcp_tool WHERE name = 'b' AND available = 0 AND permission = 'deny'`).Scan(&n)
	if n != 1 {
		t.Error("missing tool b was deleted or changed, want it kept unavailable with its permission")
	}

	// It comes back with the permission the user gave it.
	if err := db.SyncMCPTools(ctx, "gh", []MCPTool{{Name: "b"}}); err != nil {
		t.Fatal(err)
	}
	if got := toolPermissions(t, db, "gh"); got["b"] != PermissionDeny {
		t.Errorf("returned tool b = %q, want deny", got["b"])
	}
}

func TestRemoveMCPServer(t *testing.T) {
	tests := []struct {
		name       string
		referenced bool
		wantHidden bool
	}{
		{"no history is deleted", false, false},
		{"referenced by tool_call is hidden", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			db, _ := openTest(t)
			addTestServer(t, db, "gh")
			if err := db.SyncMCPTools(ctx, "gh", []MCPTool{{Name: "a"}}); err != nil {
				t.Fatal(err)
			}
			if tt.referenced {
				mustExec(t, db, `INSERT INTO provider (id, code, name, kind, base_url) VALUES (1, 'p', 'p', 'cloud', 'x')`)
				mustExec(t, db, `INSERT INTO model (id, provider_id, model_name) VALUES (1, 1, 'm')`)
				mustExec(t, db, `INSERT INTO conversation (id, model_id, created_at) VALUES (1, 1, 0)`)
				mustExec(t, db, `INSERT INTO message (id, conversation_id, role, created_at) VALUES (1, 1, 'assistant', 0)`)
				mustExec(t, db, `INSERT INTO tool_call (message_id, tool_id, status) SELECT 1, id, 'ok' FROM mcp_tool`)
			}

			hidden, err := db.RemoveMCPServer(ctx, "gh")
			if err != nil {
				t.Fatal(err)
			}
			if hidden != tt.wantHidden {
				t.Errorf("hidden = %v, want %v", hidden, tt.wantHidden)
			}
			if _, err := db.MCPServer(ctx, "gh"); !errors.Is(err, ErrNotFound) {
				t.Errorf("MCPServer after remove: %v, want ErrNotFound", err)
			}
			var rows int
			db.db.QueryRow(`SELECT count(*) FROM mcp_server`).Scan(&rows)
			if want := map[bool]int{true: 1, false: 0}[tt.wantHidden]; rows != want {
				t.Errorf("mcp_server rows = %d, want %d", rows, want)
			}
			if _, err := db.RemoveMCPServer(ctx, "gh"); !errors.Is(err, ErrNotFound) {
				t.Errorf("second remove: %v, want ErrNotFound", err)
			}

			// The name is free again; a hidden server comes back with its tools.
			addTestServer(t, db, "gh")
			if tt.wantHidden {
				if got := toolPermissions(t, db, "gh"); got["a"] != PermissionAsk {
					t.Errorf("tools of the returned server = %v, want a", got)
				}
			}
		})
	}
}

func TestAddMCPServer_NameTaken(t *testing.T) {
	db, _ := openTest(t)
	addTestServer(t, db, "gh")
	err := db.AddMCPServer(context.Background(), MCPServer{Name: "gh", Transport: "http", CommandOrURL: "http://x"})
	if !errors.Is(err, ErrMCPServerNameTaken) {
		t.Errorf("err = %v, want ErrMCPServerNameTaken", err)
	}
}

func TestReplaceCatalog(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	run := json.RawMessage(`{"transport":"stdio","command_or_url":"npx a"}`)
	err := db.ReplaceCatalog(ctx, []CatalogEntry{
		{RegistryName: "io.github/a", Description: "Alpha files", RunConfig: run},
		{RegistryName: "io.github/b", Recommended: true},
		{RegistryName: "io.github/c"},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = db.AddMCPServer(ctx, MCPServer{Name: "c", CatalogEntry: "io.github/c", Transport: "stdio", CommandOrURL: "x"})
	if err != nil {
		t.Fatal(err)
	}
	// a and c leave the registry: a goes, c stays for its server.
	if err := db.ReplaceCatalog(ctx, []CatalogEntry{{RegistryName: "io.github/b"}, {RegistryName: "io.github/d"}}); err != nil {
		t.Fatal(err)
	}

	names := func(query string, rec bool) []string {
		entries, err := db.Catalog(ctx, query, rec)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range entries {
			out = append(out, e.RegistryName)
		}
		return out
	}
	if got, want := names("", false), []string{"io.github/b", "io.github/c", "io.github/d"}; !slices.Equal(got, want) {
		t.Errorf("catalog = %v, want %v", got, want)
	}
	if got := names("_", false); len(got) != 0 {
		t.Errorf("query _ = %v, want nothing: it is not a wildcard", got)
	}
	if got := names("D", false); !slices.Equal(got, []string{"io.github/d"}) {
		t.Errorf("query D = %v", got)
	}
}

func TestReportLocalModel(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	if err := db.SyncBuiltin(ctx, provider.Builtin); err != nil {
		t.Fatal(err)
	}
	size := int64(100)
	half, done := 0.5, 1.0
	unknown := LocalModel{HFRepo: "org/repo", Quantization: "Q4_K_M", OllamaName: "hf.co/org/repo:Q4_K_M", Status: LocalReady}
	if err := db.ReportLocalModel(ctx, unknown); !errors.Is(err, ErrNotFound) {
		t.Errorf("report of a model nobody asked for: %v, want ErrNotFound", err)
	}
	if _, _, err := db.StartLocalModel(ctx, "org/repo", "Q4_K_M", "hf.co/org/repo:Q4_K_M"); err != nil {
		t.Fatal(err)
	}
	report := func(m LocalModel) {
		t.Helper()
		m.HFRepo, m.Quantization, m.OllamaName = "org/repo", "Q4_K_M", "hf.co/org/repo:Q4_K_M"
		if err := db.ReportLocalModel(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	available := func() bool {
		models, err := db.Models(ctx, OllamaProvider)
		if err != nil {
			t.Fatal(err)
		}
		return len(models) == 1
	}

	report(LocalModel{Status: LocalDownloading, Progress: &half, SizeBytes: &size})
	if available() {
		t.Error("a downloading model is available")
	}
	report(LocalModel{Status: LocalReady, Progress: &done})
	if !available() {
		t.Error("a ready model is not available")
	}
	models, err := db.LocalModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].Status != LocalReady || *models[0].SizeBytes != 100 || *models[0].Progress != 1 {
		t.Fatalf("local models = %+v, want one ready of 100 bytes", models)
	}

	if err := db.RemoveLocalModel(ctx, models[0].ID); err != nil {
		t.Fatal(err)
	}
	if available() {
		t.Error("a removed model is still available")
	}
	if err := db.RemoveLocalModel(ctx, models[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second remove: %v, want ErrNotFound", err)
	}
}

func TestStartLocalModel(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	if err := db.SyncBuiltin(ctx, provider.Builtin); err != nil {
		t.Fatal(err)
	}
	want := LocalModel{HFRepo: "org/repo", Quantization: "Q4_K_M", OllamaName: "hf.co/org/repo:Q4_K_M"}
	start := func(wantStarted bool) LocalModel {
		t.Helper()
		m, started, err := db.StartLocalModel(ctx, want.HFRepo, want.Quantization, want.OllamaName)
		if err != nil {
			t.Fatal(err)
		}
		if started != wantStarted {
			t.Errorf("started = %v, want %v", started, wantStarted)
		}
		return m
	}

	m := start(true)
	if m.ID == 0 || m.Status != LocalDownloading || m.OllamaName != want.OllamaName || m.Progress != nil {
		t.Errorf("new model = %+v, want downloading %s", m, want.OllamaName)
	}
	var rows, available int
	err := db.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(available), 0) FROM model WHERE model_name = ?`,
		want.OllamaName).Scan(&rows, &available)
	if err != nil {
		t.Fatal(err)
	}
	if rows != 1 || available != 0 {
		t.Errorf("model rows = %d, available = %d, want one unavailable row", rows, available)
	}

	if again := start(false); again.ID != m.ID {
		t.Errorf("second start = %+v, want the same model %d", again, m.ID)
	}

	if err := db.ReportLocalModel(ctx, LocalModel{HFRepo: want.HFRepo, Quantization: want.Quantization,
		OllamaName: want.OllamaName, Status: LocalError, Error: "disk full"}); err != nil {
		t.Fatal(err)
	}
	if retry := start(true); retry.ID != m.ID || retry.Status != LocalDownloading || retry.Error != "" {
		t.Errorf("start after error = %+v, want the same model downloading again", retry)
	}
}
