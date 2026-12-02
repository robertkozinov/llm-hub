package store

import (
	"testing"
)

func mustExec(t *testing.T, db *DB, query string, args ...any) {
	t.Helper()
	if _, err := db.db.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func addTestProviders(t *testing.T, db *DB) {
	t.Helper()
	mustExec(t, db, `INSERT INTO provider (id, code, name, kind, base_url) VALUES
		(1, 'openai', 'OpenAI', 'cloud', 'https://api.openai.com/v1'),
		(2, 'proxy', 'proxy', 'cloud', 'https://proxy.example/v1')`)
}

func TestMigration_ModelUniquePerProvider(t *testing.T) {
	db, _ := openTest(t)
	addTestProviders(t, db)

	mustExec(t, db, `INSERT INTO model (provider_id, model_name) VALUES (1, 'gpt-4o'), (2, 'gpt-4o')`)
	if _, err := db.db.Exec(`INSERT INTO model (provider_id, model_name) VALUES (1, 'gpt-4o')`); err == nil {
		t.Error("the same model twice for one provider was accepted, want a unique constraint error")
	}
}

func TestMigration_NoModelCascade(t *testing.T) {
	db, _ := openTest(t)
	addTestProviders(t, db)
	mustExec(t, db, `INSERT INTO model (provider_id, model_name) VALUES (1, 'gpt-4o')`)

	if _, err := db.db.Exec(`DELETE FROM provider WHERE id = 1`); err == nil {
		t.Error("a provider with models was deleted, want a foreign key error")
	}
}

func TestMigration_ModelDefaults(t *testing.T) {
	db, _ := openTest(t)
	addTestProviders(t, db)
	mustExec(t, db, `INSERT INTO model (provider_id, model_name) VALUES (1, 'gpt-4o')`)

	var available, favorite, deprecated int
	var price *float64
	err := db.db.QueryRow(`SELECT available, favorite, deprecated, input_price FROM model`).
		Scan(&available, &favorite, &deprecated, &price)
	if err != nil {
		t.Fatal(err)
	}
	if available != 1 || favorite != 0 || deprecated != 0 || price != nil {
		t.Errorf("available=%d favorite=%d deprecated=%d input_price=%v, want 1 0 0 <nil>",
			available, favorite, deprecated, price)
	}
}

// The model table is rebuilt by the second migration; the tables of figure 4
// that point at it must point at the new table.
func TestMigration_ModelReferencesSurvive(t *testing.T) {
	db, _ := openTest(t)
	addTestProviders(t, db)
	mustExec(t, db, `INSERT INTO model (id, provider_id, model_name) VALUES (10, 1, 'gpt-4o')`)

	tests := []struct {
		name  string
		valid string
		bad   string
	}{
		{
			"local_model",
			`INSERT INTO local_model (model_id, hf_repo, status) VALUES (10, 'org/repo', 'ready')`,
			`INSERT INTO local_model (model_id, hf_repo, status) VALUES (99, 'org/repo2', 'ready')`,
		},
		{
			"conversation",
			`INSERT INTO conversation (model_id, created_at) VALUES (10, 0)`,
			`INSERT INTO conversation (model_id, created_at) VALUES (99, 0)`,
		},
		{
			"request_log",
			`INSERT INTO request_log (model_id, created_at) VALUES (10, 0)`,
			`INSERT INTO request_log (model_id, created_at) VALUES (99, 0)`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mustExec(t, db, tt.valid)
			if _, err := db.db.Exec(tt.bad); err == nil {
				t.Error("a row pointing at a missing model was accepted, want a foreign key error")
			}
		})
	}

	rows, err := db.db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Error("PRAGMA foreign_key_check reports violations")
	}
}

func TestMigration_GatewayTokenUnique(t *testing.T) {
	db, _ := openTest(t)
	mustExec(t, db, `INSERT INTO gateway_token (name, hash, prefix, created_at) VALUES ('sdk', 'h1', 'llmhub_abcd', 0)`)

	tests := []struct {
		name  string
		query string
	}{
		{"same name", `INSERT INTO gateway_token (name, hash, prefix, created_at) VALUES ('sdk', 'h2', 'llmhub_efgh', 0)`},
		{"same hash", `INSERT INTO gateway_token (name, hash, prefix, created_at) VALUES ('cli', 'h1', 'llmhub_abcd', 0)`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := db.db.Exec(tt.query); err == nil {
				t.Error("accepted, want a unique constraint error")
			}
		})
	}
}
