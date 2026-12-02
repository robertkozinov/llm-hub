package store

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

var testSpecs = []provider.Spec{
	{Code: "openai", Name: "OpenAI", Kind: provider.KindCloud, BaseURL: "https://api.openai.com/v1"},
	{Code: "ollama", Name: "Ollama", Kind: provider.KindLocal, BaseURL: "http://127.0.0.1:11434/v1"},
}

func ptr[T any](v T) *T { return &v }

func mustProvider(t *testing.T, db *DB, code string) Provider {
	t.Helper()
	p, err := db.Provider(context.Background(), code)
	if err != nil {
		t.Fatalf("Provider(%q): %v", code, err)
	}
	return p
}

func modelNames(t *testing.T, db *DB, code string) []string {
	t.Helper()
	models, err := db.Models(context.Background(), code)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range models {
		names = append(names, m.Name)
	}
	return names
}

func TestSyncBuiltin(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)

	if err := db.SyncBuiltin(ctx, testSpecs); err != nil {
		t.Fatal(err)
	}
	ps, err := db.Providers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 {
		t.Fatalf("got %d providers, want 2: %+v", len(ps), ps)
	}
	openai := mustProvider(t, db, "openai")
	if !openai.Builtin || !openai.Enabled || openai.Kind != provider.KindCloud || openai.KeychainRef != "" {
		t.Errorf("openai = %+v", openai)
	}

	// The user's key and timeout survive; a new address in the code reaches the row.
	openai.KeychainRef = "openai"
	openai.FirstByteTimeout = ptr(time.Minute)
	if err := db.SaveProvider(ctx, openai, nil); err != nil {
		t.Fatal(err)
	}
	changed := slices.Clone(testSpecs)
	changed[0].BaseURL = "https://new.openai.example/v1"
	if err := db.SyncBuiltin(ctx, changed); err != nil {
		t.Fatal(err)
	}

	got := mustProvider(t, db, "openai")
	if got.BaseURL != "https://new.openai.example/v1" || got.KeychainRef != "openai" ||
		got.FirstByteTimeout == nil || *got.FirstByteTimeout != time.Minute || got.ID != openai.ID {
		t.Errorf("after the second SyncBuiltin openai = %+v", got)
	}
	if ps, _ := db.Providers(ctx); len(ps) != 2 {
		t.Errorf("SyncBuiltin added duplicates: %+v", ps)
	}
}

func TestProvider_NotFound(t *testing.T) {
	db, _ := openTest(t)
	if _, err := db.Provider(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestSaveProvider_Custom(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)

	p := Provider{Code: "proxy", Name: "proxy", Kind: provider.KindCloud, BaseURL: "https://proxy.example/v1", KeychainRef: "proxy"}
	if err := db.SaveProvider(ctx, p, []Model{{Name: "m1"}}); err != nil {
		t.Fatal(err)
	}
	first := mustProvider(t, db, "proxy")

	p.BaseURL = "https://proxy2.example/v1"
	if err := db.SaveProvider(ctx, p, nil); err != nil {
		t.Fatal(err)
	}
	got := mustProvider(t, db, "proxy")
	if got.ID != first.ID || got.BaseURL != "https://proxy2.example/v1" || got.Builtin || !got.Enabled {
		t.Errorf("after upsert = %+v, first = %+v", got, first)
	}
	if names := modelNames(t, db, "proxy"); !slices.Equal(names, []string{"m1"}) {
		t.Errorf("models = %v; nil models must leave them as they are", names)
	}
}

func TestSyncModels(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	if err := db.SyncBuiltin(ctx, testSpecs); err != nil {
		t.Fatal(err)
	}

	steps := []struct {
		name   string
		models []string
		want   []string
	}{
		{"first sync", []string{"a", "b"}, []string{"a", "b"}},
		{"b is gone, c is new", []string{"a", "c"}, []string{"a", "c"}},
		{"b is back", []string{"a", "b", "c"}, []string{"a", "b", "c"}},
	}
	ids := map[string]int64{}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			var models []Model
			for _, n := range st.models {
				models = append(models, Model{Name: n})
			}
			if err := db.SyncModels(ctx, "openai", models); err != nil {
				t.Fatal(err)
			}
			if got := modelNames(t, db, "openai"); !slices.Equal(got, st.want) {
				t.Errorf("available models = %v, want %v", got, st.want)
			}
			// A model keeps its id across syncs, so references to it stay valid.
			rows, err := db.db.Query(`SELECT id, model_name FROM model`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var id int64
				var name string
				if err := rows.Scan(&id, &name); err != nil {
					t.Fatal(err)
				}
				if old, ok := ids[name]; ok && old != id {
					t.Errorf("model %s changed id %d -> %d", name, old, id)
				}
				ids[name] = id
			}
		})
	}
}

func TestSyncModels_KeepsFavorite(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	if err := db.SyncBuiltin(ctx, testSpecs); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncModels(ctx, "openai", []Model{{Name: "a"}}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `UPDATE model SET favorite = 1`)

	if err := db.SyncModels(ctx, "openai", []Model{{Name: "a", InputPrice: ptr(1.5)}}); err != nil {
		t.Fatal(err)
	}
	models, err := db.Models(ctx, "openai")
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || !models[0].Favorite || models[0].InputPrice == nil || *models[0].InputPrice != 1.5 {
		t.Errorf("models = %+v, want favorite kept and the price updated", models)
	}
}

func TestSyncModels_UnknownProvider(t *testing.T) {
	db, _ := openTest(t)
	if err := db.SyncModels(context.Background(), "nope", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// NULL means "unknown", which must not turn into 0: a free model and a model
// with an unknown price are different things.
func TestModels_RoundTrip(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	if err := db.SyncBuiltin(ctx, testSpecs); err != nil {
		t.Fatal(err)
	}

	tests := []Model{
		{Provider: "openai", Name: "unknown"},
		{
			Provider:       "openai",
			Name:           "full",
			DisplayName:    "Full",
			Kind:           "chat",
			ContextLength:  ptr[int64](128000),
			MaxOutput:      ptr[int64](16384),
			InputPrice:     ptr(0.15),
			OutputPrice:    ptr(0.6),
			CacheReadPrice: ptr(0.0),
			ToolCall:       ptr(true),
			Reasoning:      ptr(false),
			Attachment:     ptr(true),
			Deprecated:     true,
			Available:      true,
		},
	}
	if err := db.SyncModels(ctx, "openai", tests); err != nil {
		t.Fatal(err)
	}
	got, err := db.Models(ctx, "openai")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range tests {
		t.Run(want.Name, func(t *testing.T) {
			i := slices.IndexFunc(got, func(m Model) bool { return m.Name == want.Name })
			if i < 0 {
				t.Fatalf("model %s not found in %+v", want.Name, got)
			}
			want.Available = true
			if !reflect.DeepEqual(got[i], want) {
				t.Errorf("got  %+v\nwant %+v", got[i], want)
			}
		})
	}
}

func TestRemoveProvider(t *testing.T) {
	tests := []struct {
		name         string
		code         string
		reference    string // a row that points at the provider's model
		wantProvider bool   // the row stays
	}{
		{"builtin", "openai", "", true},
		{"custom without references", "proxy", "", false},
		{"custom used in a conversation", "proxy", `INSERT INTO conversation (model_id, created_at) SELECT id, 0 FROM model`, true},
		{"custom used in the log", "proxy", `INSERT INTO request_log (model_id, created_at) SELECT id, 0 FROM model`, true},
		{"custom with a local model", "proxy", `INSERT INTO local_model (model_id, hf_repo, status) SELECT id, 'org/repo', 'ready' FROM model`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			db, _ := openTest(t)
			if err := db.SyncBuiltin(ctx, testSpecs); err != nil {
				t.Fatal(err)
			}
			p := Provider{Code: tt.code, Name: tt.code, Kind: provider.KindCloud, BaseURL: "https://x.example/v1", KeychainRef: tt.code}
			if tt.code == "openai" {
				p = mustProvider(t, db, "openai")
				p.KeychainRef = "openai"
			}
			if err := db.SaveProvider(ctx, p, []Model{{Name: "m"}}); err != nil {
				t.Fatal(err)
			}
			if tt.reference != "" {
				mustExec(t, db, tt.reference)
			}

			if err := db.RemoveProvider(ctx, tt.code); err != nil {
				t.Fatalf("RemoveProvider: %v", err)
			}

			got, err := db.Provider(ctx, tt.code)
			switch {
			case !tt.wantProvider:
				if !errors.Is(err, ErrNotFound) {
					t.Errorf("provider still there: %+v, %v", got, err)
				}
				var n int
				db.db.QueryRow(`SELECT count(*) FROM model`).Scan(&n)
				if n != 0 {
					t.Errorf("%d models left", n)
				}
			case err != nil:
				t.Fatalf("provider is gone: %v", err)
			default:
				if got.KeychainRef != "" {
					t.Errorf("KeychainRef = %q, want empty", got.KeychainRef)
				}
				if names := modelNames(t, db, tt.code); len(names) != 0 {
					t.Errorf("available models = %v, want none", names)
				}
				var n int
				db.db.QueryRow(`SELECT count(*) FROM model`).Scan(&n)
				if n != 1 {
					t.Errorf("%d models in the table, want the model kept", n)
				}
			}
		})
	}
}

func TestRemoveProvider_NotFound(t *testing.T) {
	db, _ := openTest(t)
	if err := db.RemoveProvider(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// After keys remove and keys add the models come back with their ids, so history stays linked.
func TestSaveProvider_BringsModelsBack(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := Provider{Code: "proxy", Name: "proxy", Kind: provider.KindCloud, BaseURL: "https://x.example/v1", KeychainRef: "proxy"}
	if err := db.SaveProvider(ctx, p, []Model{{Name: "m"}}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO conversation (model_id, created_at) SELECT id, 0 FROM model`)
	if err := db.RemoveProvider(ctx, "proxy"); err != nil {
		t.Fatal(err)
	}

	if err := db.SaveProvider(ctx, p, []Model{{Name: "m"}}); err != nil {
		t.Fatal(err)
	}
	if names := modelNames(t, db, "proxy"); !slices.Equal(names, []string{"m"}) {
		t.Errorf("models = %v, want [m]", names)
	}
	var n int
	db.db.QueryRow(`SELECT count(*) FROM conversation JOIN model ON model.id = conversation.model_id`).Scan(&n)
	if n != 1 {
		t.Error("the conversation lost its model")
	}
}

func TestSetting(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)

	if _, ok, err := db.Setting(ctx, "serve.shutdown_timeout"); err != nil || ok {
		t.Errorf("missing setting: ok=%v err=%v, want ok=false", ok, err)
	}
	for _, v := range []string{"10s", "20s"} { // the second write replaces the first
		if err := db.SetSetting(ctx, "serve.shutdown_timeout", v); err != nil {
			t.Fatal(err)
		}
		if got, ok, err := db.Setting(ctx, "serve.shutdown_timeout"); err != nil || !ok || got != v {
			t.Errorf("got %q ok=%v err=%v, want %s", got, ok, err, v)
		}
	}
}
