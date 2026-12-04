package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func newTestConversation(t *testing.T, db *DB, model string) Conversation {
	t.Helper()
	c, err := db.AddConversation(context.Background(), Conversation{Model: model, Source: SourceGUI})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func count(t *testing.T, db *DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// A model the provider has not listed gets a hidden row; an unknown provider is refused.
func TestAddConversation_Model(t *testing.T) {
	db, _ := openTest(t)
	addTestProviders(t, db)
	ctx := context.Background()

	c := newTestConversation(t, db, "openai/gpt-x")
	if c.Model != "openai/gpt-x" || c.Source != SourceGUI || c.UpdatedAt.IsZero() {
		t.Errorf("conversation = %+v", c)
	}
	if n := count(t, db, `SELECT count(*) FROM model WHERE model_name = 'gpt-x' AND available = 0`); n != 1 {
		t.Errorf("hidden model rows = %d, want 1", n)
	}
	newTestConversation(t, db, "openai/gpt-x") // the same row again
	if n := count(t, db, `SELECT count(*) FROM model WHERE model_name = 'gpt-x'`); n != 1 {
		t.Errorf("model rows = %d, want 1", n)
	}

	_, err := db.AddConversation(ctx, Conversation{Model: "nope/m", Source: SourceGUI})
	if !errors.Is(err, ErrUnknownProvider) {
		t.Errorf("unknown provider: err = %v, want ErrUnknownProvider", err)
	}
	missing := int64(42)
	_, err = db.AddConversation(ctx, Conversation{Model: "openai/m", SkillID: &missing, Source: SourceGUI})
	if !errors.Is(err, ErrSkillNotFound) {
		t.Errorf("missing skill: err = %v, want ErrSkillNotFound", err)
	}
}

func TestConversations_Paging(t *testing.T) {
	db, _ := openTest(t)
	addTestProviders(t, db)
	ctx := context.Background()
	var ids []int64
	for range 5 {
		ids = append(ids, newTestConversation(t, db, "openai/m").ID)
	}
	// All five share a millisecond more often than not: ties go by id.
	mustExec(t, db, `UPDATE conversation SET updated_at = 1000`)
	mustExec(t, db, `UPDATE conversation SET updated_at = 2000 WHERE id = ?`, ids[1])

	want := []int64{ids[1], ids[4], ids[3], ids[2], ids[0]}
	var got []int64
	before := int64(0)
	for {
		page, err := db.Conversations(ctx, 2, before)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, c := range page {
			got = append(got, c.ID)
		}
		before = page[len(page)-1].ID
	}
	if len(got) != len(want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ids = %v, want %v", got, want)
		}
	}
}

// Deleting a conversation takes its messages and tool calls and keeps its request log.
func TestDeleteConversation(t *testing.T) {
	db, _ := openTest(t)
	addTestProviders(t, db)
	ctx := context.Background()
	gone := newTestConversation(t, db, "openai/m")
	kept := newTestConversation(t, db, "openai/m")

	for _, c := range []Conversation{gone, kept} {
		msgID, err := db.AddMessage(ctx, c.ID, "assistant", json.RawMessage(`{"role":"assistant"}`))
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, `INSERT INTO mcp_server (name, transport, command_or_url) VALUES (?, 'stdio', 'x')`, "s"+string(rune('0'+c.ID)))
		mustExec(t, db, `INSERT INTO mcp_tool (server_id, name) VALUES (last_insert_rowid(), 't')`)
		mustExec(t, db, `INSERT INTO tool_call (message_id, tool_id, status) VALUES (?, last_insert_rowid(), 'ok')`, msgID)
		mustExec(t, db, `INSERT INTO request_log (conversation_id, created_at) VALUES (?, 0)`, c.ID)
	}

	if err := db.DeleteConversation(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Conversation(ctx, gone.ID); !errors.Is(err, ErrConversationNotFound) {
		t.Errorf("deleted conversation: err = %v", err)
	}
	checks := []struct {
		query string
		want  int
	}{
		{`SELECT count(*) FROM message`, 1},
		{`SELECT count(*) FROM tool_call`, 1},
		{`SELECT count(*) FROM request_log`, 2},
		{`SELECT count(*) FROM request_log WHERE conversation_id IS NULL`, 1},
	}
	for _, c := range checks {
		if n := count(t, db, c.query); n != c.want {
			t.Errorf("%s = %d, want %d", c.query, n, c.want)
		}
	}
	if err := db.DeleteConversation(ctx, gone.ID); !errors.Is(err, ErrConversationNotFound) {
		t.Errorf("second delete: err = %v", err)
	}
}

func TestDeleteSkill_ClearsConversations(t *testing.T) {
	db, _ := openTest(t)
	addTestProviders(t, db)
	ctx := context.Background()
	sk, err := db.AddSkill(ctx, Skill{Name: "coder", Prompt: "You write Go."})
	if err != nil {
		t.Fatal(err)
	}
	c, err := db.AddConversation(ctx, Conversation{Model: "openai/m", SkillID: &sk.ID, Source: SourceCLI})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteSkill(ctx, sk.ID); err != nil {
		t.Fatal(err)
	}
	c, err = db.Conversation(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.SkillID != nil {
		t.Errorf("skill_id = %d, want none", *c.SkillID)
	}
	if err := db.DeleteSkill(ctx, sk.ID); !errors.Is(err, ErrSkillNotFound) {
		t.Errorf("second delete: err = %v", err)
	}
}

func TestSkills_NameTaken(t *testing.T) {
	db, _ := openTest(t)
	ctx := context.Background()
	a, err := db.AddSkill(ctx, Skill{Name: "a", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddSkill(ctx, Skill{Name: "a", Prompt: "p"}); !errors.Is(err, ErrSkillNameTaken) {
		t.Errorf("add: err = %v, want ErrSkillNameTaken", err)
	}
	b, err := db.AddSkill(ctx, Skill{Name: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	name := "a"
	if _, err := db.UpdateSkill(ctx, b.ID, SkillPatch{Name: &name}); !errors.Is(err, ErrSkillNameTaken) {
		t.Errorf("rename: err = %v, want ErrSkillNameTaken", err)
	}
	if _, err := db.UpdateSkill(ctx, a.ID, SkillPatch{Name: &name}); err != nil {
		t.Errorf("rename to its own name: %v", err)
	}
}
