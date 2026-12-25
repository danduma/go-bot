//go:build sim

package host

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/harness/clock"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/topics"
)

// Time jumps far ahead right after the message was sent. Both halves still arrive at the
// time it was sent, and not when the clock next stops.
func TestSimulatedTimeWaitsForAMessageToArrive(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	sent := false
	model := scriptedModel(t, func(_ int, body string) []any {
		if strings.Contains(body, `"background_progress"`) && !sent {
			sent = true
			return backgroundCall("message_owner", ownerMessage("Flight KM-41 is cancelled.", map[string]any{"topic": "travel"}))
		}
		return backgroundText("Noted.")
	})
	root, main := t.TempDir(), uuid.NewString()
	f := newBackgroundFixture(t, root, main, model)
	service := topics.New(memory.NewFolder(filepath.Join(root, "memory")), filepath.Join(root, ".dsh", "storages", "topics.json"),
		topicChats{native: f.native, root: root, claim: (&sessionformat.ProcessClaims{}).Acquire})
	if err := service.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.b.topics = service
	if err := f.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(f.ctx, 30*time.Second)
	defer cancel()
	settle := func(ctx context.Context) error {
		for {
			work, err := f.native.Work()
			if err != nil || len(work.Busy) == 0 {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Millisecond):
			}
		}
	}
	if err := clock.Advance(ctx, start.Add(48*time.Hour), settle); err != nil {
		t.Fatal(err)
	}
	if waiting := f.b.service.Snapshot().Messages; len(waiting) != 0 {
		t.Fatalf("still on the way: %+v", waiting)
	}
	topic, err := service.Get("travel")
	if err != nil {
		t.Fatal(err)
	}
	for _, chat := range []string{topic.SessionID, main} {
		artifact, err := f.native.SessionArtifact(ctx, chat)
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, event := range artifact.Events {
			if event.Type != "assistant/message" || visibleText(event) != "Noted." {
				continue
			}
			found++
			if event.Time != start.UnixMilli() {
				data, _ := json.Marshal(event)
				t.Errorf("written at %s: %s", time.UnixMilli(event.Time).UTC(), data)
			}
		}
		if found != 1 {
			t.Errorf("%d messages in %s", found, chat)
		}
	}
}
