package secrets

import (
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

// KeychainService is the service name of the gateway's entries; the entry name is the provider code.
const KeychainService = "LLM Hub"

var _ Store = Keychain{}

// Keychain stores secrets in the macOS Keychain or the Secret Service on Linux (ADR 4).
// Any error other than ErrNotFound means the store itself failed: the keychain is
// locked, the user pressed Deny, or there is no Secret Service.
type Keychain struct {
	Service string
}

func (k Keychain) Set(name, secret string) error {
	if err := keyring.Set(k.Service, name, secret); err != nil {
		return fmt.Errorf("keychain: save %s: %w", name, err)
	}
	return nil
}

func (k Keychain) Get(name string) (string, error) {
	s, err := keyring.Get(k.Service, name)
	if err != nil {
		return "", k.wrap("read", name, err)
	}
	return s, nil
}

func (k Keychain) Delete(name string) error {
	if err := keyring.Delete(k.Service, name); err != nil {
		return k.wrap("delete", name, err)
	}
	return nil
}

func (k Keychain) wrap(op, name string, err error) error {
	if errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	return fmt.Errorf("keychain: %s %s: %w", op, name, err)
}
