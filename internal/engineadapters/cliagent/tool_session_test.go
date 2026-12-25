package cliagent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"kami/enginebridge"
	"kami/internal/cliagents/driver"
)

func TestToolSessionResolvesCurrentRunAndCopiesOptions(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	raw, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "channel:one", Parent: "parent", Channel: "one", Environment: map[string]string{"NAME": "value"}})
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*session)
	first, err := s.Submit(t.Context(), input("first"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	token := s.data.Token
	r, _ := s.find(first)
	r.Sent, r.State.Execution = true, "waiting"
	s.mu.Unlock()
	second, err := s.Submit(t.Context(), input("second"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ = s.find(second)
	r.Sent, r.State.Execution = true, "running"
	s.mu.Unlock()
	for _, byToken := range []bool{false, true} {
		var got ToolSession
		if byToken {
			got, err = e.ResolveToolSession(t.Context(), token)
		} else {
			got, err = e.ToolSessionFor(t.Context(), s.Ref())
		}
		if err != nil {
			t.Fatal(err)
		}
		if got.Token != token || got.Session != s.Ref() || got.Run != second || got.Options.Parent != "parent" || got.Options.Channel != "one" || got.FilesDir != filepath.Join(e.Root, s.Ref().Handle, "files") {
			t.Fatalf("descriptor: %+v", got)
		}
		if info, err := os.Stat(got.FilesDir); err != nil || !info.IsDir() {
			t.Fatalf("files directory: %v", err)
		}
		got.Options.Environment["NAME"] = "changed"
	}
	s.mu.Lock()
	if s.data.Options.Environment["NAME"] != "value" {
		t.Error("caller changed session options")
	}
	r.State.Execution = "completed"
	s.mu.Unlock()
	got, err := e.ResolveToolSession(t.Context(), token)
	if err != nil || got.Run != first {
		t.Fatalf("waiting descriptor: %+v %v", got, err)
	}
	if state, err := s.Inspect(t.Context(), first); err != nil || state.Execution != "waiting" {
		t.Fatalf("waiting inspect: %+v %v", state, err)
	}
}

func TestToolSessionRevokedForInactiveStoppedDeletedAndClosed(t *testing.T) {
	for _, state := range []string{"inactive", "stopped", "deleted", "closed"} {
		t.Run(state, func(t *testing.T) {
			e, _ := testEngine(t, t.TempDir())
			e.pause = true
			s := newSession(t, e).(*session)
			ref, err := s.Submit(t.Context(), input("work"))
			if err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			token := s.data.Token
			r, _ := s.find(ref)
			r.State.Execution = "waiting"
			s.mu.Unlock()
			switch state {
			case "inactive":
				s.mu.Lock()
				r.State.Execution = "completed"
				s.mu.Unlock()
			case "stopped":
				if err = s.Cancel(t.Context(), ref); err != nil {
					t.Fatal(err)
				}
			case "deleted":
				if err = e.DeleteScope(t.Context(), "application:one"); err != nil {
					t.Fatal(err)
				}
			case "closed":
				if err = e.Close(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = e.ResolveToolSession(t.Context(), token); err == nil {
				t.Error("inactive identity resolved")
			}
			if _, err = e.ToolSessionFor(t.Context(), s.Ref()); err == nil {
				t.Error("inactive reference resolved")
			}
		})
	}
}

func TestToolSessionPersistedIdentityAndRequestValidation(t *testing.T) {
	root := t.TempDir()
	e, _ := testEngine(t, root)
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	token := s.data.Token
	r, _ := s.find(ref)
	r.Sent, r.Turn = true, "turn-one"
	r.State.Context, r.State.Execution = "applied", "waiting"
	s.data.SessionID = "fixture"
	s.data.Questions = map[string]enginebridge.Interaction{"question": {ID: "question"}}
	message := r.Message.ID
	err = s.save("question.waiting", true)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	e, _ = testEngine(t, root, historyFixture(t, message, "completed", "", ""))
	got, err := e.ResolveToolSession(t.Context(), token)
	if err != nil || got.Run != ref || got.Token != token {
		t.Fatalf("restarted descriptor: %+v %v", got, err)
	}
	for _, invalid := range []string{"", ref.Session.Handle, "unknown"} {
		if _, err := e.ResolveToolSession(t.Context(), invalid); enginebridge.Code(err) != driver.SessionMissing {
			t.Fatalf("invalid identity %q: %v", invalid, err)
		}
	}
	invalid := ref.Session
	invalid.EngineRef = "native"
	if _, err := e.ToolSessionFor(t.Context(), invalid); enginebridge.Code(err) != driver.SessionMissing {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.ResolveToolSession(ctx, token); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := e.ToolSessionFor(ctx, ref.Session); err != context.Canceled {
		t.Fatal(err)
	}
}
