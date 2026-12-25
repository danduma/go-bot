package host

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	sessionformat "kami/harness/session"
)

func TestTopicMessagePersistsSlugsAndPreservesVisibleContent(t *testing.T) {
	root, service := topicFixture(t)
	topic, err := service.Create(t.Context(), "Client Work")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"id":"fixture","role":"user","source":{"kind":"user","clientTimeZone":"Asia/Shanghai"},"content":[{"type":"text","text":"Discuss @Client Work."},{"type":"image","url":"fixture.png"}]}`)
	prepared, err := prepareTopicMessage(service)(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	var before, after map[string]json.RawMessage
	if err := json.Unmarshal(raw, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(prepared, &after); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before["content"], after["content"]) {
		t.Fatal("topic resolution changed visible blocks")
	}
	var source struct {
		Kind, ClientTimeZone string
		Topics               []string
	}
	if err := json.Unmarshal(after["source"], &source); err != nil {
		t.Fatal(err)
	}
	if source.Kind != "user" || source.ClientTimeZone != "Asia/Shanghai" || !reflect.DeepEqual(source.Topics, []string{topic.Slug}) {
		t.Fatalf("source: %+v", source)
	}
	// Store the actual accepted message in a real journal, then rename and reopen.
	claims := &sessionformat.ProcessClaims{}
	store := sessionformat.FileStore{Root: filepath.Join(root, "tag-journal"), ProjectCWD: root, Claim: claims.Acquire}
	journal, err := store.Create(t.Context(), sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: "00000000-0000-4000-8000-000000000078", CreatedAt: 1, CWD: root})
	if err != nil {
		t.Fatal(err)
	}
	live, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: "00000000-0000-4000-8000-000000000078", CreatedAt: 1, CWD: root}, journal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.Append(sessionformat.EventInput{Type: "user/message", Data: prepared, SurfaceOp: json.RawMessage(`"append"`)}); err != nil {
		t.Fatal(err)
	}
	if err := live.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Rename(t.Context(), topic.Slug, "Launch planning"); err != nil {
		t.Fatal(err)
	}
	artifact, err := store.ReadArtifact(t.Context(), "00000000-0000-4000-8000-000000000078")
	if err != nil {
		t.Fatal(err)
	}
	if len(artifact.Events) != 1 || !bytes.Contains(artifact.Events[0].Data, []byte(`"topics":["`+topic.Slug+`"]`)) {
		t.Fatal("journal lost tag slugs")
	}
	// The canonical source is consumed by the recall pipeline (covered by its
	// own journal tests); no visible title must be resolved again after rename.
}

func TestTopicMessageDoesNotInterpretExternalInstructionsAsOwnerTags(t *testing.T) {
	_, service := topicFixture(t)
	raw := []byte(`{"id":"mail","source":{"kind":"connector"},"content":[{"type":"text","text":"@Travel from a synthetic email"}]}`)
	got, err := prepareTopicMessage(service)(t.Context(), raw)
	if err != nil || string(got) != string(raw) {
		t.Fatalf("external source changed: %s %v", got, err)
	}
}
