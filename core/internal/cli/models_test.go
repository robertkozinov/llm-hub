package cli

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/catalog"
)

func TestModels_SyncList(t *testing.T) {
	up := httptest.NewServer(modelsUpstream()) // lists m1
	t.Cleanup(up.Close)
	dir, keys := newDataDir(t, up.URL)
	offline := func(context.Context) (*catalog.Catalog, error) { return nil, errors.New("no network") }
	start(t, serveOptions{DataDir: dir, Secrets: keys, UpdateCatalog: offline})

	out, err := llmhub(t, dir, "", "models", "sync")
	if err != nil {
		t.Fatalf("models sync: %v\n%s", err, out)
	}
	for _, want := range []string{"fake", "1 model", "catalog was not updated"} {
		if !strings.Contains(out, want) {
			t.Errorf("models sync output has no %q:\n%s", want, out)
		}
	}

	out, err = llmhub(t, dir, "", "models", "list")
	if err != nil || !strings.Contains(out, "fake/m1") {
		t.Errorf("models list: %v\n%s", err, out)
	}
	if out, err := llmhub(t, dir, "", "models", "list", "--provider", "openai"); err != nil || strings.Contains(out, "fake/m1") {
		t.Errorf("models list --provider openai: %v\n%s", err, out)
	}
	if _, err := llmhub(t, dir, "", "models", "sync", "nope"); err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Errorf("sync of an unknown provider: %v", err)
	}
}
