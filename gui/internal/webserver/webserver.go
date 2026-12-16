// Package webserver is the web mode: the built interface and the app's API on 127.0.0.1:4001,
// for a browser instead of the Wails window.
//
// Any page in any browser on the machine can reach a loopback port, and behind this one is
// the service password of serve. So the API answers only a tab opened by the app itself:
// the app opens /?k=<key> with a one-time key, the server swaps it for an HttpOnly cookie with
// a new session token, and API requests must carry that cookie, the right Host (against DNS
// rebinding), the app's own Origin for writes and the X-LLMHub-GUI header (a cross-site form
// cannot set it). A key works once: a link left in the history or a log opens nothing.
package webserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robertkozinov/llm-hub/gui/internal/apierr"
)

const (
	SessionCookie = "llmhub_session"
	// GUIHeader is set by the page on every API request, in the window too.
	GUIHeader = "X-LLMHub-GUI"
	keyParam  = "k"
	// MaxSessions is how many browser sessions stay valid; each menu click opens a new one.
	MaxSessions = 8
	// CSP: the page loads only its own scripts and talks only to its own origin, so a script
	// slipped into a model's answer could neither run inline nor send anything elsewhere.
	// Inline styles stay allowed: React sets style attributes (menus at the pointer, bars).
	CSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'"
)

// WithCSP sets the Content-Security-Policy header on what h serves.
func WithCSP(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", CSP)
		h.ServeHTTP(w, r)
	})
}

// /v1 is not here: the page does not use it, other programs go to serve with their own password.
var apiPrefixes = []string{"/api", "/app"}

// IsAPI tells the paths the Go side answers from the paths of the interface's files.
func IsAPI(p string) bool {
	for _, prefix := range apiPrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

// RequireGUIHeader refuses requests without GUIHeader: 403 forbidden.
func RequireGUIHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(GUIHeader) != "1" {
			apierr.Write(w, http.StatusForbidden, "forbidden", "requests come only from the LLM Hub interface")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func randomToken() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails (crypto/rand)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Server is the web mode's handler: the guarded API and the built interface.
type Server struct {
	assets fs.FS
	files  http.Handler
	api    http.Handler
	port   string
	hosts  map[string]bool

	mu       sync.Mutex
	key      string   // the one outstanding link key; "" — none
	sessions []string // oldest first, at most MaxSessions
}

// New serves api for API paths and the built interface for the rest; port is the listening
// one, Host must name it.
func New(assets fs.FS, api http.Handler, port int) *Server {
	p := strconv.Itoa(port)
	return &Server{
		assets: assets,
		files:  http.FileServerFS(assets),
		api:    RequireGUIHeader(api),
		port:   p,
		hosts:  map[string]bool{"127.0.0.1:" + p: true, "localhost:" + p: true},
	}
}

// NewLink is the address the app opens or prints. Its key replaces any earlier unused one.
func (s *Server) NewLink() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.key = randomToken()
	return "http://127.0.0.1:" + s.port + "/?" + keyParam + "=" + url.QueryEscape(s.key)
}

// redeem swaps the outstanding key for a new session token; "" if the key is not it.
func (s *Server) redeem(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !equal(key, s.key) {
		return ""
	}
	s.key = ""
	session := randomToken()
	s.sessions = append(s.sessions, session)
	if len(s.sessions) > MaxSessions {
		s.sessions = s.sessions[len(s.sessions)-MaxSessions:]
	}
	return session
}

func (s *Server) hasSession(r *http.Request) bool {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, session := range s.sessions {
		if equal(c.Value, session) {
			return true
		}
	}
	return false
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.hosts[r.Host] {
		apierr.Write(w, http.StatusForbidden, "forbidden", "unexpected Host "+strconv.Quote(r.Host))
		return
	}
	if q := r.URL.Query(); q.Has(keyParam) {
		session := s.redeem(q.Get(keyParam))
		if session == "" {
			apierr.Write(w, http.StatusForbidden, "forbidden", "the link is used or wrong, open LLM Hub from the app's menu")
			return
		}
		// Path=/ although only /api and /app need it: the page reads its session state through them.
		http.SetCookie(w, &http.Cookie{
			Name: SessionCookie, Value: session, Path: "/",
			HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
		q.Del(keyParam)
		target := r.URL.Path
		if len(q) > 0 {
			target += "?" + q.Encode()
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	if r.URL.Path == "/v1" || strings.HasPrefix(r.URL.Path, "/v1/") {
		apierr.Write(w, http.StatusNotFound, "unknown_url", "the gateway is llmhub serve itself, not this address")
		return
	}
	if !IsAPI(r.URL.Path) {
		w.Header().Set("Content-Security-Policy", CSP)
		serveFile(w, r, s.assets, s.files)
		return
	}
	if !s.hasSession(r) {
		apierr.Write(w, http.StatusUnauthorized, "web_session_required", "open LLM Hub in the browser from the app's menu")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
		apierr.Write(w, http.StatusForbidden, "forbidden", "cross-origin request")
		return
	}
	s.api.ServeHTTP(w, r)
}

func serveFile(w http.ResponseWriter, r *http.Request, assets fs.FS, files http.Handler) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if _, err := fs.Stat(assets, name); err != nil && path.Ext(name) == "" {
		http.ServeFileFS(w, r, assets, "index.html")
		return
	}
	files.ServeHTTP(w, r)
}

func sameOrigin(r *http.Request) bool {
	if origin := r.Header.Get("Origin"); origin != "" {
		return origin == "http://"+r.Host
	}
	return r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

func equal(a, b string) bool { // constant time, and never equal to an empty secret
	return b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Listen accepts only loopback addresses: the API behind it carries the service password.
func Listen(addr string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("web mode listens only on a loopback address, not %q", host)
	}
	return net.Listen("tcp", addr)
}

// Serve serves h on ln until ctx is done.
func Serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Open chat streams would hold Shutdown for its whole timeout; closing them is fine.
		if srv.Shutdown(shutdownCtx) != nil {
			srv.Close()
		}
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}
