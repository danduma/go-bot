package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"kami/harness/memory"
	"kami/harness/recall"
	sessionformat "kami/harness/session"
)

func TestTopicRecallUsesStoredSlugsAcrossJournalRestart(t *testing.T) {
	root := t.TempDir()
	header := sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: "topic-recall", CreatedAt: 1, CWD: root}
	store := sessionformat.FileStore{Root: filepath.Join(root, "sessions"), ProjectCWD: root, Claim: (&sessionformat.ProcessClaims{}).Acquire}
	journal, err := store.Create(t.Context(), header)
	if err != nil {
		t.Fatal(err)
	}
	live, err := sessionformat.NewLiveSession(header, journal)
	if err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"id":"saved","role":"user","source":{"kind":"user","topics":["client-work"]},"content":[{"type":"text","text":"Discuss @Clients."}]}`)
	if _, err := live.Append(sessionformat.EventInput{Type: "user/message", Data: raw, SurfaceOp: json.RawMessage(`"append"`)}); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, artifact, err := store.Open(t.Context(), header.ID)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := sessionformat.RestoreLiveSession(artifact, reopened)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	folder := memory.NewFolder(filepath.Join(root, "memory"))
	// The original topic has a new name; a different topic now has its old name.
	// Replay must retain only the original slug, never rebind the owner's text.
	for _, note := range []memory.Note{
		{Path: "topics/client-work/topic.md", Type: "Topic", Title: "Launch planning", Body: "ORIGINAL_TOPIC"},
		{Path: "topics/client-work/preferences.md", Type: "Preference", Body: "ORIGINAL_RULE"},
		{Path: "topics/another/topic.md", Type: "Topic", Title: "Clients", Body: "UNRELATED_TOPIC"},
		{Path: "topics/another/preferences.md", Type: "Preference", Body: "UNRELATED_RULE"},
	} {
		if _, _, err := folder.Save(t.Context(), note, memory.Source{By: "owner"}); err != nil {
			t.Fatal(err)
		}
	}
	// This test drives recall and journal code directly; no model is constructed.
	loop := &NativeLoop{session: restored}
	engine := recall.Engine{Folder: folder}
	var incoming recall.Turn
	loop.SetRecall(func(ctx context.Context, turn recall.Turn) (recall.Result, error) {
		incoming = turn
		result, err := engine.Recall(ctx, "folder", turn)
		if !strings.Contains(result.Always, "ORIGINAL_RULE") || strings.Contains(result.Always, "UNRELATED_RULE") {
			t.Fatalf("rebound stored tag: %s", result.Always)
		}
		return result, err
	}, folder.Root(), root)
	if err := loop.prepareRecall(t.Context(), raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(incoming.Message, "@Clients") || len(incoming.MessageTopics) != 1 || incoming.MessageTopics[0] != "client-work" {
		t.Fatalf("incoming recall: %+v", incoming)
	}
	history := loop.RecallHistoryTurn()
	if len(history.History) != 1 || len(history.HistoryTopics[0]) != 1 || history.HistoryTopics[0][0] != "client-work" {
		t.Fatalf("history: %v", history)
	}
	if err := loop.prepareRecall(t.Context(), json.RawMessage(`{"id":"next","role":"user","source":{"kind":"user","topics":[]},"content":[{"type":"text","text":"Continue."}]}`)); err != nil {
		t.Fatal(err)
	}
}
