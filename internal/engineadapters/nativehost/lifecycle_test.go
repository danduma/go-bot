package nativehost

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/harness/session"
)

func TestDeleteScopeRemovesOnlyOwnedSessionsAndKeepsWorkspace(t *testing.T) {
	root := t.TempDir()
	e := testEngine(t, root, &recordingModel{})
	removedSettings := map[string]bool{}
	e.DeleteSessionSettings = func(_ context.Context, ids []string) error {
		for _, id := range ids {
			removedSettings[id] = true
		}
		return nil
	}
	e.JournalRoot = filepath.Join(root, ".dsh", "sessions")
	ownA, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "application:one"})
	if err != nil {
		t.Fatal(err)
	}
	ownB, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "application:one"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "application:two"})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, s := range []enginebridge.Session{ownA, ownB} {
		id, _ := NativeSessionID(s.Ref())
		ids = append(ids, id)
	}
	if err = e.DeleteScope(t.Context(), "application:one"); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if !removedSettings[id] {
			t.Fatal("session settings not removed", id)
		}
		if _, ok := e.Host.Session(id); ok {
			t.Fatal("runtime still live", id)
		}
		file, _ := (sessionformat.FileStore{Root: e.JournalRoot, ProjectCWD: filepath.Join(root, "workspaces", id)}).Path(id)
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal("owned journal retained", err)
		}
		records, _ := e.Metadata.ListScope("application:one")
		if len(records) != 0 {
			t.Fatal("ownership retained")
		}
	}
	if _, err = e.Resume(t.Context(), other.Ref()); err != nil {
		t.Fatal("unrelated session removed", err)
	}
	if _, err = e.Resume(t.Context(), ownA.Ref()); enginebridge.Code(err) != "session_unavailable" {
		t.Fatal("deleted session resumed", err)
	}
	if err = e.DeleteScope(t.Context(), "application:one"); err != nil {
		t.Fatal("cleanup retry failed", err)
	}
	if err = e.DeleteScope(t.Context(), "personal"); enginebridge.Code(err) != "invalid_input" {
		t.Fatal("allowed personal purge", err)
	}
}

func TestDeleteScopeAbortsARunningTurn(t *testing.T) {
	root := t.TempDir()
	model := &streamingProbe{started: make(chan struct{}), release: make(chan struct{})}
	e := testEngine(t, root, model)
	e.JournalRoot = filepath.Join(root, ".dsh", "sessions")
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "application:one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Submit(t.Context(), textInput("never finishes")); err != nil {
		t.Fatal(err)
	}
	<-model.started
	if _, err := s.Submit(t.Context(), textInput("queued behind it")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := e.DeleteScope(ctx, "application:one"); err != nil {
		t.Fatal(err)
	}
	if sessions, _ := e.Host.StreamSessions(); len(sessions) != 0 {
		t.Fatal("deleted session kept running")
	}
	if records, _ := e.Metadata.ListScope("application:one"); len(records) != 0 {
		t.Fatal("ownership retained")
	}
}
