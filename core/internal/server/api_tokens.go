package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// A name says which program uses the password: "cursor", "my-script".
var tokenNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// prefixLen is how much of a password the list shows to tell passwords apart:
// "llmhub_" and five random characters, too few to guess the rest.
const prefixLen = 12

// NewPassword is "llmhub_" and 32 random bytes: long and random enough that a plain
// sha256 of it is safe to store (ADR 4).
func NewPassword() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails since Go 1.24
	return "llmhub_" + base64.RawURLEncoding.EncodeToString(b)
}

// addToken creates a gateway password; the answer is the only place it is ever shown.
func (s *Server) addToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if !tokenNameRe.MatchString(req.Name) {
		writeError(w, badRequest("invalid_token_name",
			fmt.Sprintf("password name %q: use up to 64 latin letters, digits, dots, hyphens and underscores", req.Name)))
		return
	}

	password := NewPassword()
	err := s.change(r.Context(), func() error {
		return s.DB.AddToken(r.Context(), req.Name, sha256.Sum256([]byte(password)), password[:prefixLen])
	})
	if errors.Is(err, store.ErrTokenNameTaken) {
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusConflict,
			Message:    fmt.Sprintf("a password named %q already exists: pick another name or remove it first", req.Name),
			Type:       "invalid_request_error",
			Code:       "token_name_taken",
		})
		return
	}
	if err != nil {
		s.internalError(w, "add gateway password", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"name": req.Name, "token": password})
}

type tokenView struct {
	Name      string    `json:"name"`
	Prefix    string    `json:"prefix"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.DB.Tokens(r.Context())
	if err != nil {
		s.internalError(w, "list gateway passwords", err)
		return
	}
	data := []tokenView{}
	for _, t := range tokens {
		data = append(data, tokenView{Name: t.Name, Prefix: t.Prefix, CreatedAt: t.CreatedAt.UTC()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

// removeToken takes effect at once: the next request with the password gets 401.
func (s *Server) removeToken(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	err := s.change(r.Context(), func() error { return s.DB.RemoveToken(r.Context(), name) })
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusNotFound,
			Message:    fmt.Sprintf("no password named %q", name),
			Type:       "invalid_request_error",
			Code:       "token_not_found",
		})
		return
	}
	if err != nil {
		s.internalError(w, "remove gateway password", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
