package cliagent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
)

// These checkpoints are real, synced journal rows. The resumed CLI fixture
// rejects any unexpected turn/start, making duplicate execution a test failure.
func TestCrashCheckpointsDeliverAndPublishOnce(t *testing.T) {
	for _, phase := range []string{"written", "sent", "ended", "parent_told"} {
		t.Run(phase, func(t *testing.T) {
			root := t.TempDir()
			e, _ := testEngine(t, root)
			e.pause = true
			s := newSession(t, e).(*session)
			ref, err := s.Submit(t.Context(), input("work"))
			if err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			r, _ := s.find(ref)
			if phase != "written" {
				s.data.Picked = &cliagents.Picked{Account: cliagents.Account{ID: "first", CLI: cliagents.Codex, Enabled: true}}
				s.data.SessionID = "fixture"
				r.Sent = true
				r.Turn = "turn-one"
				r.State.Execution = "running"
			}
			if phase == "ended" || phase == "parent_told" {
				r.Text = "Done."
				s.finish(r, "completed", nil)
			}
			if phase == "parent_told" {
				s.data.Notices[0].Accepted = true
			}
			if err = s.save("checkpoint", true); err != nil {
				t.Fatal(err)
			}
			message := r.Message.ID
			s.mu.Unlock()
			if err = e.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			var paths []string
			switch phase {
			case "written":
				paths = []string{fixture(t, startTurn(renderText(input("work")), endTurn))}
			case "sent":
				paths = []string{historyFixture(t, message, "completed", "", "")}
			}
			b := &fixtureBackend{t: t, recordings: paths}
			var mu sync.Mutex
			notices := map[string]int{}
			restarted, err := Open(t.Context(), Options{Root: root, Backend: b, Notify: func(_ context.Context, n Notice) error { mu.Lock(); defer mu.Unlock(); notices[n.ID]++; return nil }})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = restarted.Close(context.Background()) })
			resumed, err := restarted.Resume(t.Context(), s.Ref())
			if err != nil {
				t.Fatal(err)
			}
			if st := await(t, resumed, ref); st.Execution != "completed" {
				t.Fatal(st)
			}
			until := time.Now().Add(time.Second)
			for time.Now().Before(until) {
				mu.Lock()
				count := notices["task:"+ref.Handle+":result"]
				mu.Unlock()
				if phase == "parent_told" || count == 1 {
					break
				}
				time.Sleep(time.Millisecond)
			}
			mu.Lock()
			count := notices["task:"+ref.Handle+":result"]
			mu.Unlock()
			want := 1
			if phase == "parent_told" {
				want = 0
			}
			if count != want {
				t.Fatalf("notices=%d want %d", count, want)
			}
			out, err := resumed.Result(t.Context(), ref)
			if err != nil || out.ID != "turn-one" || out.Content[0].Text != "Done." {
				t.Fatal(out, err)
			}
		})
	}
}
func historyFixture(t *testing.T, message, status, extra, tail string) string {
	t.Helper()
	header := `{"in":{"id":1,"jsonrpc":"2.0","method":"initialize","params":"$_"}}
{"out":{"id":1,"result":{}}}
{"in":{"jsonrpc":"2.0","method":"initialized"}}
{"in":{"id":2,"jsonrpc":"2.0","method":"thread/resume","params":{"threadId":"fixture","excludeTurns":true,"...":true}}}
{"out":{"id":2,"result":{"thread":{"id":"fixture"}}}}
{"in":{"id":3,"jsonrpc":"2.0","method":"thread/turns/list","params":"$_"}}
`
	header += fmt.Sprintf(`{"out":{"id":3,"result":{"data":[{"id":"turn-one","status":%q,"items":[{"type":"userMessage","clientId":%q,"content":[]},{"type":"agentMessage","text":"Done."}]}]%s}}}
`, status, message, extra)
	path := filepath.Join(t.TempDir(), "history.jsonl")
	if err := os.WriteFile(path, []byte(header+tail), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestTornAppendIsTruncatedButCompleteCorruptionIsReported(t *testing.T) {
	root := t.TempDir()
	e, _ := testEngine(t, root)
	s := newSession(t, e)
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, s.Ref().Handle, "journal.jsonl")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(original, []byte(`{"kind":"wri`)...), 0600); err != nil {
		t.Fatal(err)
	}
	restored, _ := testEngine(t, root)
	if _, err = restored.Resume(t.Context(), s.Ref()); err != nil {
		t.Fatal(err)
	}
	if err = restored.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("not json\n")
	_ = f.Close()
	if _, err = Open(t.Context(), Options{Root: root, Backend: &fixtureBackend{t: t}}); err == nil {
		t.Fatal("complete corrupt row was ignored")
	}
}
func TestUnsentMessageAfterFinishedTurnStillRuns(t *testing.T) {
	root := t.TempDir()
	e, _ := testEngine(t, root)
	e.pause = true
	s := newSession(t, e).(*session)
	first, err := s.Submit(t.Context(), input("first"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(first)
	r.Turn = "earlier"
	r.Text = "first result"
	s.finish(r, "completed", nil)
	if err = s.save("ended", true); err != nil {
		t.Fatal(err)
	}
	s.mu.Unlock()
	later, err := s.Submit(t.Context(), input("later"))
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	restarted, _ := testEngine(t, root, fixture(t, startTurn(renderText(input("later")), endTurn)))
	resumed, err := restarted.Resume(t.Context(), s.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if st := await(t, resumed, later); st.Execution != "completed" {
		t.Fatal(st)
	}
}
func TestHandoverCarriesTaskMessagesToolsAndExistingFiles(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("original task"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, _ := s.find(ref)
	r.Sent = true
	s.data.Transcript = []string{"User: original task", "Assistant: progress", "Tool: edit saved.go", "User: later correction"}
	r.State.Execution = "running"
	s.handover(r, "Quota exhausted.")
	for _, want := range []string{"original task", "progress", "edit saved.go", "later correction", "Earlier file changes are already in the folder"} {
		if !strings.Contains(r.Message.Text, want) {
			t.Fatalf("handover lost %q: %s", want, r.Message.Text)
		}
	}
	if r.ID != ref.Handle || r.Sent {
		t.Fatal("handover changed run identity or sent early")
	}
}
func TestRecoveryStopsAfterTwoAttemptsWithoutProgress(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, _ := s.find(ref)
	r.Sent = true
	r.Recoveries = 1
	if err = s.restore(); enginebridge.Code(err) != driver.ExecutionFailed {
		t.Fatal(err)
	}
	r.Recoveries = 1
	r.Turn = "progress"
	s.event(driver.Event{Kind: driver.Said, TurnID: "progress", Text: "Some progress"})
	if r.Recoveries != 0 {
		t.Fatal("progress did not reset recovery count")
	}
}
func TestJournalHasWholeMessagesButNoDeltas(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e).(*session)
	r, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	run, _ := s.find(r)
	run.Sent = true
	run.Turn = "turn-one"
	s.event(driver.Event{Kind: driver.Text, TurnID: "turn-one", Text: "delta-only"})
	s.event(driver.Event{Kind: driver.Said, TurnID: "turn-one", Text: "whole message"})
	s.mu.Unlock()
	data, err := os.ReadFile(filepath.Join(s.folder(), "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "delta-only") || !strings.Contains(string(data), "whole message") {
		t.Fatal(string(data))
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if !json.Valid([]byte(line)) {
			t.Fatal("invalid journal row")
		}
	}
}
