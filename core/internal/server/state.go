package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/router"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// state is what a request needs from the store, read once when the state is built.
// It is never changed: a change of providers or passwords builds a new one.
type state struct {
	router *router.Router
	tokens map[[32]byte]string // sha256 of a gateway password -> its name
}

type stateKey struct{}

// stateFrom returns the snapshot the request started with (see auth): a request sees
// one snapshot from start to end, even if a change lands in the middle of it.
func stateFrom(ctx context.Context) *state {
	return ctx.Value(stateKey{}).(*state)
}

// change runs fn, which writes the store, and rebuilds the snapshot. Both run under
// writeMu: if the rebuild ran outside it, a snapshot built before a later change could
// be stored after the snapshot built by that change, and the gateway would miss it.
// If fn fails, the snapshot stays as it was.
func (s *Server) change(ctx context.Context, fn func() error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := fn(); err != nil {
		return err
	}
	return s.rebuild(ctx)
}

// rebuild reads providers, keys and passwords and swaps the snapshot. Call it only
// under writeMu or before the server takes requests. Keys are read here, not per
// request (ADR 4); a keychain failure marks the provider instead of failing the gateway.
func (s *Server) rebuild(ctx context.Context) error {
	providers, err := s.DB.Providers(ctx)
	if err != nil {
		return fmt.Errorf("read providers: %w", err)
	}
	tokens, err := s.DB.TokenHashes(ctx)
	if err != nil {
		return fmt.Errorf("read gateway passwords: %w", err)
	}

	general := map[string]timeouts{}
	entries := make([]router.Entry, 0, len(providers))
	for _, p := range providers {
		if !visible(p) {
			continue
		}
		g, ok := general[p.Kind]
		if !ok {
			g = s.generalTimeouts(ctx, p.Kind)
			general[p.Kind] = g
		}
		e := router.Entry{
			Kind: p.Kind,
			Conn: provider.Conn{
				Code:             p.Code,
				BaseURL:          p.BaseURL,
				API:              provider.APIOf(p.Code),
				FirstByteTimeout: cmp.Or(value(p.FirstByteTimeout), g.firstByte),
				IdleTimeout:      cmp.Or(value(p.IdleTimeout), g.idle),
			},
			KeyErr: secrets.ErrNotFound,
		}
		if p.KeychainRef != "" {
			e.Conn.APIKey, e.KeyErr = s.Secrets.Get(p.KeychainRef)
			if e.KeyErr != nil && !errors.Is(e.KeyErr, secrets.ErrNotFound) {
				s.Logger.Warn("read provider key", "provider", p.Code, "error", e.KeyErr)
			}
		}
		entries = append(entries, e)
	}

	s.state.Store(&state{router: router.New(entries), tokens: tokens})
	return nil
}

type timeouts struct {
	firstByte time.Duration
	idle      time.Duration
}

// generalTimeouts is the setting for the kind if the user has set one, else the default
// for the kind. A broken setting is logged and ignored rather than stopping the gateway.
func (s *Server) generalTimeouts(ctx context.Context, kind string) timeouts {
	t := timeouts{firstByte: defaults.CloudFirstByteTimeout, idle: defaults.CloudIdleTimeout}
	if kind == provider.KindLocal {
		t = timeouts{firstByte: defaults.LocalFirstByteTimeout, idle: defaults.LocalIdleTimeout}
	}
	firstByteKey, idleKey := store.TimeoutSettings(kind)
	for key, dst := range map[string]*time.Duration{firstByteKey: &t.firstByte, idleKey: &t.idle} {
		d, ok, err := s.DB.DurationSetting(ctx, key)
		if err != nil {
			s.Logger.Warn("setting ignored", "error", err)
		}
		if ok {
			*dst = d
		}
	}
	return t
}

func value(d *time.Duration) time.Duration {
	if d == nil {
		return 0
	}
	return *d
}
