package store

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A model sync must not fail while the request log writes at the same time. The writer
// pauses between batches, as the real one does: a writer that never lets go would starve
// any other connection, whatever the lock mode.
func TestSyncModelsWhileLogWrites(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "llmhub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveProvider(ctx, Provider{Code: "p", Name: "p", Kind: "local", BaseURL: "http://x"}, nil); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			db.AddLog(ctx, []LogEntry{{CreatedAt: time.Now(), Provider: "p", Model: "m"}})
			time.Sleep(time.Millisecond)
		}
	})
	defer func() { close(stop); wg.Wait() }()
	for i := range 300 {
		if err := db.SyncModels(ctx, "p", []Model{{Name: "m1"}}); err != nil {
			t.Fatalf("sync %d: %v", i, err)
		}
	}
}
