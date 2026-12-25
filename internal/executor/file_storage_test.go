package executor

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"kami/harness/session"
	"kami/internal/testsupport/session"
)

func TestNativeFileStorageReopensOnlyItsSession(t *testing.T) {
	ctx := context.Background()
	claims := &session.ProcessClaims{}
	cwd := "/root/harness/workspaces/root"
	storage := NativeFileStorage{
		Store:     sessionformat.FileStore{Root: filepath.Join(t.TempDir(), ".dsh", "sessions"), ProjectCWD: cwd, Claim: claims.Acquire},
		SessionID: "root",
	}
	header := sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: "other", CreatedAt: time.Now().UnixMilli(), CWD: cwd}
	if _, err := storage.CreateNative(ctx, header); err == nil {
		t.Fatal("another Session was created in this one's storage")
	}
	header.ID = "root"
	journal, err := storage.CreateNative(ctx, header)
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	opened, artifact, err := storage.OpenNative(ctx)
	if err != nil || artifact.Header.ID != "root" {
		t.Fatalf("reopen = %+v, %v", artifact.Header, err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
}
