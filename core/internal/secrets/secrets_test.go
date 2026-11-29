package secrets

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

var _ Store = (*Memory)(nil)

func TestMemory_SetGet(t *testing.T) {
	m := NewMemory()
	if err := m.Set("openai", "sk-1"); err != nil {
		t.Fatal(err)
	}
	got, err := m.Get("openai")
	if err != nil || got != "sk-1" {
		t.Errorf("Get = %q, %v; want sk-1, nil", got, err)
	}
}

func TestMemory_GetUnknown(t *testing.T) {
	_, err := NewMemory().Get("nope")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
}

func TestMemory_Delete(t *testing.T) {
	m := NewMemory()
	_ = m.Set("openai", "sk-1")
	if err := m.Delete("openai"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get("openai"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after Delete want ErrNotFound, got %v", err)
	}
	if err := m.Delete("openai"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Delete: want ErrNotFound, got %v", err)
	}
}

func TestMemory_Concurrent(t *testing.T) {
	m := NewMemory()
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			name := fmt.Sprintf("p%d", i%5)
			_ = m.Set(name, "k")
			_, _ = m.Get(name)
		})
	}
	wg.Wait()
}
