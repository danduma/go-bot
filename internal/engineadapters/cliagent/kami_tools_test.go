package cliagent

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
)

type toolsBackend struct {
	*fixtureBackend
	openedOptions chan cliagents.OpenSession
}

func (b *toolsBackend) Open(ctx context.Context, o cliagents.OpenSession) (*cliagents.Connection, error) {
	b.openedOptions <- o
	return b.fixtureBackend.Open(ctx, o)
}

func TestEngineOffersPersistedRandomIdentityToHost(t *testing.T) {
	root := t.TempDir()
	var identity string
	var reference enginebridge.SessionRef
	for attempt := range 2 {
		path := fixture(t, startTurn(renderText(input("hello")), endTurn))
		if attempt == 1 {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			replay := strings.ReplaceAll(string(data), `"method":"thread/start"`, `"method":"thread/resume"`)
			replay = strings.ReplaceAll(replay, `"sandbox":"danger-full-access"`, `"sandbox":"danger-full-access","threadId":"fixture","excludeTurns":true`)
			replay = strings.ReplaceAll(replay, "turn-one", "turn-two")
			if err := os.WriteFile(path, []byte(replay), 0600); err != nil {
				t.Fatal(err)
			}
		}
		b := &toolsBackend{fixtureBackend: &fixtureBackend{t: t, recordings: []string{path}}, openedOptions: make(chan cliagents.OpenSession, 1)}
		e, err := Open(t.Context(), Options{Root: root, Backend: b, Tools: func(ref enginebridge.SessionRef, session string) driver.ToolServer {
			if session == "" || session == ref.Handle {
				t.Error("identity must be opaque and distinct from handle")
			}
			if identity != "" && identity != session {
				t.Error("identity changed after restart")
			}
			identity = session
			return driver.KamiTools(session, "/tmp/isolated.sock")
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close(context.Background()) })
		var s enginebridge.Session
		if attempt == 0 {
			s = newSession(t, e)
			reference = s.Ref()
		} else {
			s, err = e.Resume(t.Context(), reference)
			if err != nil {
				t.Fatal(err)
			}
		}
		r, err := s.Submit(t.Context(), input("hello"))
		if err != nil {
			t.Fatal(err)
		}
		if state := await(t, s, r); state.Execution != "completed" {
			t.Fatal(state)
		}
		var o cliagents.OpenSession
		select {
		case o = <-b.openedOptions:
		case <-time.After(5 * time.Second):
			t.Fatal("worker was not opened")
		}
		if o.Token != identity || !slices.Equal(o.Tools.Arguments, []string{"mcp", "--session", identity}) {
			t.Errorf("identity was not passed to worker and MCP: %+v", o)
		}
		if err := e.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}
