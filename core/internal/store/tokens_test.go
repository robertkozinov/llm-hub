package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"
)

func TestTokens(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	sdk := sha256.Sum256([]byte("llmhub_sdk"))
	cli := sha256.Sum256([]byte("llmhub_cli"))

	if err := db.AddToken(ctx, "sdk", sdk, "llmhub_sdk"); err != nil {
		t.Fatal(err)
	}
	if err := db.AddToken(ctx, "cli", cli, "llmhub_cli"); err != nil {
		t.Fatal(err)
	}
	if err := db.AddToken(ctx, "sdk", sha256.Sum256([]byte("other")), "x"); !errors.Is(err, ErrTokenNameTaken) {
		t.Errorf("same name: %v, want ErrTokenNameTaken", err)
	}

	hashes, err := db.TokenHashes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(hashes) != 2 || hashes[sdk] != "sdk" || hashes[cli] != "cli" {
		t.Errorf("TokenHashes = %v", hashes)
	}

	list, err := db.Tokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "cli" || list[1].Prefix != "llmhub_sdk" {
		t.Errorf("Tokens = %+v, want cli and sdk by name", list)
	}
	if since := time.Since(list[0].CreatedAt); since < 0 || since > time.Minute {
		t.Errorf("CreatedAt = %v", list[0].CreatedAt)
	}

	if err := db.RemoveToken(ctx, "sdk"); err != nil {
		t.Fatal(err)
	}
	if err := db.RemoveToken(ctx, "sdk"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second remove: %v, want ErrNotFound", err)
	}
	if hashes, _ := db.TokenHashes(ctx); len(hashes) != 1 {
		t.Errorf("after remove TokenHashes = %v", hashes)
	}
}

func TestDurationSetting(t *testing.T) {
	tests := []struct {
		name    string
		value   string // "" — no row
		want    time.Duration
		wantOK  bool
		wantErr bool
	}{
		{"not set", "", 0, false, false},
		{"set", "90s", 90 * time.Second, true, false},
		{"garbage", "soon", 0, false, true},
		{"negative", "-5s", 0, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, _ := openTest(t)
			if tt.value != "" {
				mustExec(t, db, `INSERT INTO setting (key, value) VALUES ('k', ?)`, tt.value)
			}
			got, ok, err := db.DurationSetting(context.Background(), "k")
			if got != tt.want || ok != tt.wantOK || (err != nil) != tt.wantErr {
				t.Errorf("got %v ok=%v err=%v; want %v ok=%v error=%v", got, ok, err, tt.want, tt.wantOK, tt.wantErr)
			}
		})
	}
}
