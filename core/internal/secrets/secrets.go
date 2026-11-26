// Package secrets stores provider API keys (ADR 4).
package secrets

import (
	"errors"
	"fmt"
	"sync"
)

var ErrNotFound = errors.New("secret not found")

// Store keeps secrets by name. Implementations must be safe for concurrent use.
type Store interface {
	Set(name, secret string) error
	Get(name string) (string, error)
	Delete(name string) error
}

// Memory is a Store kept in process memory; used until Keychain is added, and in tests.
type Memory struct {
	mu      sync.RWMutex
	secrets map[string]string
}

func NewMemory() *Memory {
	return &Memory{secrets: make(map[string]string)}
}

func (m *Memory) Set(name, secret string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.secrets[name] = secret
	return nil
}

func (m *Memory) Get(name string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.secrets[name]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	return s, nil
}

func (m *Memory) Delete(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.secrets[name]; !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	delete(m.secrets, name)
	return nil
}
