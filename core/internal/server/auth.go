package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// auth checks "Authorization: Bearer <gateway password>" on every route.
// Hashes are compared instead of the strings so that timing reveals neither the
// password nor its length.
func (s *server) auth(next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(s.GatewayToken))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		got := sha256.Sum256([]byte(token))
		if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			writeError(w, &llm.APIError{
				HTTPStatus: http.StatusUnauthorized,
				Message:    "invalid gateway password: send it as Authorization: Bearer <password>",
				Type:       "invalid_request_error",
				Code:       "invalid_api_key",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}
