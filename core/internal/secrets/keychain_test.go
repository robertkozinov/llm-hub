//go:build keychain

// These tests touch the real keychain and may show an access prompt: go test -tags keychain ./internal/secrets/
package secrets

import (
	"errors"
	"testing"
)

func TestKeychain(t *testing.T) {
	k := Keychain{Service: "LLM Hub test"}
	const name = "llmhub-test-provider"
	t.Cleanup(func() { k.Delete(name) })

	if _, err := k.Get(name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get before Set: %v, want ErrNotFound", err)
	}
	if err := k.Set(name, "sk-first"); err != nil {
		t.Fatal(err)
	}
	if err := k.Set(name, "sk-second"); err != nil { // overwrite, as keys add does
		t.Fatal(err)
	}
	if got, err := k.Get(name); err != nil || got != "sk-second" {
		t.Fatalf("Get = %q, %v; want sk-second", got, err)
	}
	if err := k.Delete(name); err != nil {
		t.Fatal(err)
	}
	if err := k.Delete(name); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Delete: %v, want ErrNotFound", err)
	}
	if _, err := k.Get(name); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after Delete: %v, want ErrNotFound", err)
	}
}
