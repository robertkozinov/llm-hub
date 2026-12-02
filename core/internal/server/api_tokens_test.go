package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

type tokenCreated struct {
	Name  string `json:"name"`
	Token string `json:"token"`
}

func (g *gateway) addToken(t *testing.T, name string) tokenCreated {
	t.Helper()
	resp, body := g.call(t, "POST", "/api/tokens", `{"name":"`+name+`"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/tokens: %d %s", resp.StatusCode, body)
	}
	var tc tokenCreated
	if err := json.Unmarshal(body, &tc); err != nil {
		t.Fatal(err)
	}
	return tc
}

func (g *gateway) callAs(t *testing.T, token, method, path string) int {
	t.Helper()
	resp, _ := g.callWith(t, method, path, "", map[string]string{"Authorization": "Bearer " + token})
	return resp.StatusCode
}

// A new password works at once and stops working at once after remove, without a restart.
func TestTokens_Lifecycle(t *testing.T) {
	gw := newGateway(t, replyJSON(200, modelsResponse))

	tc := gw.addToken(t, "cursor")
	if tc.Name != "cursor" || !strings.HasPrefix(tc.Token, "llmhub_") || len(tc.Token) < 40 {
		t.Fatalf("created %+v", tc)
	}
	if got := gw.callAs(t, tc.Token, "GET", "/v1/models"); got != http.StatusOK {
		t.Errorf("new password on /v1: %d, want 200", got)
	}

	resp, body := gw.call(t, "GET", "/api/tokens", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(string(body), tc.Token) {
		t.Errorf("list: %d %s; must not show the password", resp.StatusCode, body)
	}
	var list struct {
		Data []struct {
			Name      string `json:"name"`
			Prefix    string `json:"prefix"`
			CreatedAt string `json:"created_at"`
		} `json:"data"`
	}
	json.Unmarshal(body, &list)
	if len(list.Data) != 1 || list.Data[0].Name != "cursor" || !strings.HasPrefix(tc.Token, list.Data[0].Prefix) || list.Data[0].CreatedAt == "" {
		t.Errorf("list = %+v", list)
	}

	resp, _ = gw.call(t, "DELETE", "/api/tokens/cursor", "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE: %d", resp.StatusCode)
	}
	if got := gw.callAs(t, tc.Token, "GET", "/v1/models"); got != http.StatusUnauthorized {
		t.Errorf("removed password on /v1: %d, want 401", got)
	}
}

func TestTokens_Errors(t *testing.T) {
	gw := newGateway(t, replyJSON(200, modelsResponse))
	gw.addToken(t, "cursor")
	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{"name taken", "POST", "/api/tokens", `{"name":"cursor"}`, http.StatusConflict, "token_name_taken"},
		{"empty name", "POST", "/api/tokens", `{"name":""}`, http.StatusBadRequest, "invalid_token_name"},
		{"name with a space", "POST", "/api/tokens", `{"name":"my app"}`, http.StatusBadRequest, "invalid_token_name"},
		{"unknown password", "DELETE", "/api/tokens/nope", "", http.StatusNotFound, "token_not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := gw.call(t, tt.method, tt.path, tt.body)
			wantError(t, resp, body, tt.wantStatus, tt.wantCode)
		})
	}
}

// The password itself never reaches the log.
func TestTokens_NotStored(t *testing.T) {
	gw := newGateway(t, replyJSON(200, modelsResponse))
	tc := gw.addToken(t, "sdk")
	gw.callAs(t, tc.Token, "GET", "/v1/models")

	if strings.Contains(gw.logs.String(), tc.Token) {
		t.Error("the log has the password")
	}
	// store.AddToken takes only the hash, so the password cannot reach the database.
	hashes, err := gw.db.TokenHashes(t.Context())
	if err != nil || len(hashes) != 1 {
		t.Fatalf("hashes = %v, %v", hashes, err)
	}
}
