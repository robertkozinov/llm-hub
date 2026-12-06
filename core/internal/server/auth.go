package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// serviceClient is the client name of requests made with the service password: our CLI and GUI.
const serviceClient = "llmhub"

// auth checks "Authorization: Bearer <password>" on every route and pins the
// snapshot for the rest of the request. The service password opens /api, /internal and /v1;
// a gateway password from tokens add opens /v1 only. Passwords are compared by
// their sha256, so timing reveals neither a password nor its length: the map lookup
// is over hashes of long random strings.
func (s *Server) auth(next http.Handler) http.Handler {
	service := sha256.Sum256([]byte(s.ServiceToken))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := s.state.Load()
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		got := sha256.Sum256([]byte(token))
		bearer := strings.EqualFold(scheme, "Bearer")
		_, isUser := st.tokens[got]

		ri := infoFrom(r.Context())
		switch {
		case bearer && subtle.ConstantTimeCompare(got[:], service[:]) == 1:
			ri.client = serviceClient
		case bearer && isUser && (strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/internal/")):
			writeError(w, &llm.APIError{
				HTTPStatus: http.StatusForbidden,
				Message:    "this gateway password opens only /v1: /api is for the llmhub CLI and GUI",
				Type:       "invalid_request_error",
				Code:       "forbidden",
			})
			return
		case bearer && isUser:
			ri.client, ri.token = st.tokens[got], st.tokens[got]
		default:
			writeError(w, &llm.APIError{
				HTTPStatus: http.StatusUnauthorized,
				Message:    "invalid gateway password: send it as Authorization: Bearer <password>",
				Type:       "invalid_request_error",
				Code:       "invalid_api_key",
			})
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), stateKey{}, st)))
	})
}
