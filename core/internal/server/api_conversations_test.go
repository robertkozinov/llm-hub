package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

type conversationJSON struct {
	ID        int64   `json:"id"`
	Title     *string `json:"title"`
	Model     string  `json:"model"`
	SkillID   *int64  `json:"skill_id"`
	Source    string  `json:"source"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
	Messages  []struct {
		ID      int64           `json:"id"`
		Role    string          `json:"role"`
		Message json.RawMessage `json:"message"`
	} `json:"messages"`
}

// callJSON sends the request, checks the status and decodes the body into out.
func (g *gateway) callJSON(t *testing.T, method, path, body string, status int, out any) {
	t.Helper()
	resp, data := g.call(t, method, path, body)
	if resp.StatusCode != status {
		t.Fatalf("%s %s: status = %d, want %d; body %s", method, path, resp.StatusCode, status, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s %s: %v\n%s", method, path, err, data)
		}
	}
}

func TestConversations_CRUD(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))

	var c conversationJSON
	gw.callJSON(t, "POST", "/api/conversations", `{"model":"fake/m1","title":"First"}`, http.StatusCreated, &c)
	if c.ID == 0 || c.Model != "fake/m1" || c.Title == nil || *c.Title != "First" || c.Source != "gui" || c.SkillID != nil {
		t.Errorf("created = %+v", c)
	}

	var sk skillView
	gw.callJSON(t, "POST", "/api/skills", `{"name":"coder","prompt":"You write Go."}`, http.StatusCreated, &sk)
	var patched conversationJSON
	gw.callJSON(t, "PATCH", fmt.Sprintf("/api/conversations/%d", c.ID),
		fmt.Sprintf(`{"title":"Renamed","skill_id":%d,"model":"fake/m2"}`, sk.ID), http.StatusOK, &patched)
	if *patched.Title != "Renamed" || patched.SkillID == nil || *patched.SkillID != sk.ID || patched.Model != "fake/m2" {
		t.Errorf("patched = %+v", patched)
	}
	gw.callJSON(t, "PATCH", fmt.Sprintf("/api/conversations/%d", c.ID), `{"skill_id":null}`, http.StatusOK, &patched)
	if patched.SkillID != nil || *patched.Title != "Renamed" {
		t.Errorf("after skill_id null = %+v", patched)
	}

	if _, err := gw.db.AddMessage(context.Background(), c.ID, "user", json.RawMessage(`{"role":"user","content":"hi","x_field":1}`)); err != nil {
		t.Fatal(err)
	}
	var got conversationJSON
	gw.callJSON(t, "GET", fmt.Sprintf("/api/conversations/%d", c.ID), "", http.StatusOK, &got)
	if len(got.Messages) != 1 || got.Messages[0].Role != "user" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	jsonEqual(t, []byte(`{"role":"user","content":"hi","x_field":1}`), got.Messages[0].Message)

	var list struct{ Data []conversationJSON }
	gw.callJSON(t, "GET", "/api/conversations?limit=10", "", http.StatusOK, &list)
	if len(list.Data) != 1 || list.Data[0].ID != c.ID || list.Data[0].Messages != nil {
		t.Errorf("list = %+v", list.Data)
	}

	gw.callJSON(t, "DELETE", fmt.Sprintf("/api/conversations/%d", c.ID), "", http.StatusNoContent, nil)
	resp, body := gw.call(t, "GET", fmt.Sprintf("/api/conversations/%d", c.ID), "")
	wantError(t, resp, body, http.StatusNotFound, "conversation_not_found")
}

func TestConversations_Errors(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))
	tests := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"model without provider", "POST", "/api/conversations", `{"model":"m1"}`, 400, "invalid_model"},
		{"unknown provider", "POST", "/api/conversations", `{"model":"nope/m1"}`, 404, "model_not_found"},
		{"missing skill", "POST", "/api/conversations", `{"model":"fake/m1","skill_id":7}`, 404, "skill_not_found"},
		{"bad source", "POST", "/api/conversations", `{"model":"fake/m1","source":"web"}`, 400, "invalid_parameter"},
		{"unknown field", "POST", "/api/conversations", `{"model":"fake/m1","color":1}`, 400, "invalid_json"},
		{"bad limit", "GET", "/api/conversations?limit=0", "", 400, "invalid_parameter"},
		{"id not a number", "GET", "/api/conversations/abc", "", 404, "conversation_not_found"},
		{"missing conversation", "PATCH", "/api/conversations/99", `{"title":"x"}`, 404, "conversation_not_found"},
		{"missing for delete", "DELETE", "/api/conversations/99", "", 404, "conversation_not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := gw.call(t, tt.method, tt.path, tt.body)
			wantError(t, resp, body, tt.status, tt.code)
		})
	}
}

func TestSkills_CRUD(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))

	var sk skillView
	gw.callJSON(t, "POST", "/api/skills", `{"name":" coder ","description":"Go","prompt":"You write Go."}`, http.StatusCreated, &sk)
	if sk.ID == 0 || sk.Name != "coder" || sk.Description != "Go" || sk.UpdatedAt.IsZero() {
		t.Errorf("created = %+v", sk)
	}
	resp, body := gw.call(t, "POST", "/api/skills", `{"name":"coder","prompt":"again"}`)
	wantError(t, resp, body, http.StatusConflict, "skill_name_taken")
	resp, body = gw.call(t, "POST", "/api/skills", `{"name":"x"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid_parameter")

	var c conversationJSON
	gw.callJSON(t, "POST", "/api/conversations", fmt.Sprintf(`{"model":"fake/m1","skill_id":%d}`, sk.ID), http.StatusCreated, &c)

	var patched skillView
	gw.callJSON(t, "PATCH", fmt.Sprintf("/api/skills/%d", sk.ID), `{"prompt":"You write Rust."}`, http.StatusOK, &patched)
	if patched.Prompt != "You write Rust." || patched.Name != "coder" {
		t.Errorf("patched = %+v", patched)
	}
	var list struct{ Data []skillView }
	gw.callJSON(t, "GET", "/api/skills", "", http.StatusOK, &list)
	if len(list.Data) != 1 || list.Data[0].Prompt != "You write Rust." {
		t.Errorf("list = %+v", list.Data)
	}

	gw.callJSON(t, "DELETE", fmt.Sprintf("/api/skills/%d", sk.ID), "", http.StatusNoContent, nil)
	gw.callJSON(t, "GET", fmt.Sprintf("/api/conversations/%d", c.ID), "", http.StatusOK, &c)
	if c.SkillID != nil {
		t.Errorf("conversation skill_id = %d after the skill was deleted", *c.SkillID)
	}
	resp, body = gw.call(t, "DELETE", fmt.Sprintf("/api/skills/%d", sk.ID), "")
	wantError(t, resp, body, http.StatusNotFound, "skill_not_found")
}
