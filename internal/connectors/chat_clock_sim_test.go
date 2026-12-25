//go:build sim

package connectors

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/internal/authorization"
)

// The chat watcher looks after real sign-ins and retries. If it used simulated
// time, every simulated day would stop thousands of times for it.
func TestChatWatcherDoesNotStopTheSimulatedClock(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	f := newFixture(t)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	delivered := make(chan string, 1)
	s, err := Open(context.Background(), Options{Path: f.options.Path, Credentials: f.credentials, Authorization: f.authorization, MCP: f.mcp, Transport: f.web, Every: time.Hour,
		Chat: &ChatOptions{
			Resolve: func(context.Context, string, string) (ChatRequest, error) {
				return ChatRequest{Service: "google", Continuation: "Find the synthetic meeting"}, nil
			},
			Resume: func(_ context.Context, _, id, _ string) error { delivered <- id; return nil },
		}})
	if err != nil {
		t.Fatal(err)
	}
	f.Service = s // The fixture closes it.
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(t.Context(), Input{Service: "google", Index: &[]string{}, Values: map[string]string{"clientId": "synthetic-app", "clientSecret": "synthetic-secret"}}); err != nil {
		t.Fatal(err)
	}
	// A card that waits for its sign-in must not slow the days down either.
	if flow, err := s.StartChat(t.Context(), "owner", "card"); err != nil || flow.Status != "signin" {
		t.Fatalf("start: %+v %v", flow, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stops := 0
	if err := clock.Advance(ctx, start.Add(24*time.Hour), func(context.Context) error { stops++; return nil }); err != nil {
		t.Fatal(err)
	}
	// The connection looks for work every hour. A look every 30 seconds would make 2,880 stops.
	if stops > 100 {
		t.Fatalf("the clock stopped %d times in one day", stops)
	}

	// Signing in still resumes the task at once, without any time passing.
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "oauth2.googleapis.com" {
			_, _ = io.WriteString(w, `{"access_token":"synthetic-access","refresh_token":"synthetic-refresh","expires_in":3600}`)
			return
		}
		_, _ = io.WriteString(w, `{"email":"me@example.com"}`)
	})
	out, err := f.authorization.Begin(t.Context(), record("google"), "browser", authorization.Interaction{Prompt: func(_ context.Context, p authorization.Prompt) (string, error) {
		u, err := url.Parse(p.Loopback.AuthorizationURL)
		if err != nil {
			return "", err
		}
		return u.Query().Get("redirect_uri") + "?" + url.Values{"code": {"synthetic-code"}, "state": {u.Query().Get("state")}}.Encode(), nil
	}})
	if err != nil || out.Status != "authorized" {
		t.Fatal(out, err)
	}
	select {
	case <-delivered:
	case <-time.After(10 * time.Second):
		t.Fatal("the sign-in did not resume the task")
	}
	until(t, "completed", func() bool {
		flow, err := s.ReadChat(t.Context(), "owner", "card")
		return err == nil && flow.Status == "completed"
	})
}

// Preparing a sign-in happens in real time, so the wait for it must end while
// simulated time stands still.
func TestChatSignInIsPreparedWhileTheClockStands(t *testing.T) {
	t.Cleanup(clock.Start(time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)))
	f := newFixture(t)
	looked := 0
	f.options.Chat = &ChatOptions{
		Resolve: func(context.Context, string, string) (ChatRequest, error) {
			return ChatRequest{Service: "google", Continuation: "Find the synthetic meeting"}, nil
		},
		Authorization: func(context.Context, string, any) (json.RawMessage, error) {
			if looked++; looked < 3 {
				return json.RawMessage(`[]`), nil
			}
			entry := authorization.EntryView{}
			entry.Key, entry.InFlight = record("google"), true
			return json.Marshal([]authorization.EntryView{entry})
		},
	}
	if err := f.store.add(Connection{ID: "google", Service: "google", Method: App, Name: "Google", Access: ReadOnly, Index: []string{}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if flow, err := f.StartChat(ctx, "owner", "card"); err != nil || flow.Status != "signin" || looked != 3 {
		t.Fatalf("looked %d times: %+v %v", looked, flow, err)
	}
}
