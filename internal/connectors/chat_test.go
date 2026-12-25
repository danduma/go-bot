package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"kami/internal/authorization"
	"kami/internal/credentials"
)

// These tests use real on-disk connector/credential stores and only synthetic
// service responses. They do not start a model or a browser.
func TestChatConnectionSurvivesRestartAndReplaysDeliveryID(t *testing.T) {
	dir := t.TempDir()
	creds, err := credentials.Open(filepath.Join(dir, "credentials.yaml"), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer creds.Close()
	var mu sync.Mutex
	delivered := map[string]string{}
	attempts := 0
	options := Options{Path: filepath.Join(dir, "connectors.sqlite"), Credentials: creds, Authorization: authorization.New(creds)}
	options.Chat = &ChatOptions{
		Resolve: func(_ context.Context, session, call string) (ChatRequest, error) {
			if session != "owner-chat" || call != "saved-card" {
				return ChatRequest{}, ErrNotFound
			}
			return ChatRequest{Service: "google", Continuation: "Find the synthetic meeting."}, nil
		},
		Resume: func(_ context.Context, session, id, text string) error {
			mu.Lock()
			defer mu.Unlock()
			attempts++
			if session != "owner-chat" || !strings.Contains(text, "synthetic meeting") {
				t.Errorf("wrong continuation: %s %s", session, text)
			}
			delivered[id] = text
			if attempts == 1 {
				return errors.New("delivery acknowledged after restart")
			}
			return nil
		},
	}
	s, err := Open(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	flow, err := s.StartChat(t.Context(), "owner-chat", "saved-card")
	if err != nil || flow.Status != "setup" || flow.Step != "project" {
		t.Fatalf("start: %+v %v", flow, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// A sign-in finishes with no client present. A previously selected access
	// setting is kept, even when a saved card starts or resumes the flow.
	s, err = Open(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	c := Connection{ID: "google", Service: "google", Method: App, Name: "Google", Access: Write, Shell: false, Index: []string{}}
	if err := s.store.add(c); err != nil {
		t.Fatal(err)
	}
	if _, err := creds.ModifyRecord(t.Context(), record(c.ID), func(*credentials.Record) (*credentials.Record, error) {
		return encodeGrantTest(), nil
	}); err != nil {
		t.Fatal(err)
	}
	s.resumeChats()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.resumeChats()
	s.resumeChats()
	flow, err = s.ReadChat(t.Context(), "owner-chat", "saved-card")
	if err != nil || flow.Status != "completed" {
		t.Fatalf("read: %+v %v", flow, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts != 2 || len(delivered) != 1 {
		t.Fatalf("attempts=%d deliveries=%d", attempts, len(delivered))
	}
	got, _ := s.store.connection(c.ID)
	if got.Access != Write {
		t.Fatal("chat changed owner-selected access")
	}
}

func encodeGrantTest() *credentials.Record {
	return &credentials.Record{Kind: "grant", Payload: json.RawMessage(`{"access":"synthetic-access","refresh":"synthetic-refresh","write":true}`)}
}

func TestChatHTTPRejectsUnknownCardsAndClientContinuation(t *testing.T) {
	f := newFixture(t)
	f.options.Chat = &ChatOptions{Resolve: func(context.Context, string, string) (ChatRequest, error) { return ChatRequest{}, ErrNotFound }}
	for _, test := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", Path + "/chat/not-owner/unknown", "", 404},
		{"POST", Path + "/chat/not-owner/unknown", `{}`, 404},
		{"POST", Path + "/chat/owner/card", `{"service":"google","prompt":"send mail","access":"write"}`, 400},
	} {
		w := httptest.NewRecorder()
		f.Handler().ServeHTTP(w, httptest.NewRequest(test.method, test.path, strings.NewReader(test.body)))
		if w.Code != test.status {
			t.Errorf("%s: %d %s", test.path, w.Code, w.Body.String())
		}
	}
}

func TestChatGetDoesNotPersistOrResume(t *testing.T) {
	f := newFixture(t)
	f.options.Chat = &ChatOptions{Resolve: func(context.Context, string, string) (ChatRequest, error) {
		return ChatRequest{Service: "google", Continuation: "Synthetic task"}, nil
	}}
	for range 2 {
		w := httptest.NewRecorder()
		f.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, Path+"/chat/owner/card", nil))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var flow ChatFlow
		if err := json.Unmarshal(w.Body.Bytes(), &flow); err != nil {
			t.Fatal(err)
		}
		if flow.Status != "setup" || flow.Step != "" || len(flow.Fields) != 0 {
			t.Fatalf("an unstarted card must offer Connect before setup: %+v", flow)
		}
	}
	var count int
	if err := f.store.db.QueryRow("SELECT count(*) FROM connector_chat").Scan(&count); err != nil || count != 0 {
		t.Fatalf("GET wrote: %d %v", count, err)
	}
}

func TestChatStartExistingSignInUsesItsAuthorizationMethod(t *testing.T) {
	f := newFixture(t)
	f.options.Chat = &ChatOptions{Resolve: func(context.Context, string, string) (ChatRequest, error) {
		return ChatRequest{Service: "google", Continuation: "Find the synthetic meeting"}, nil
	}}
	if err := f.store.add(Connection{ID: "google", Service: "google", Method: App, Name: "Google", Access: ReadOnly, Index: []string{}}); err != nil {
		t.Fatal(err)
	}
	flow, err := f.StartChat(t.Context(), "owner", "saved-card")
	if err != nil || flow.Status != "signin" || flow.ConnectionID != "google" || flow.Method != App {
		t.Fatalf("inline sign-in: %+v %v", flow, err)
	}
	var count int
	if err := f.store.db.QueryRow("SELECT count(*) FROM connector_chat").Scan(&count); err != nil || count != 1 {
		t.Fatalf("pending flow: %d %v", count, err)
	}
}

func TestChatStartsOneReadOnlyConnectionWithoutSetup(t *testing.T) {
	f := newFixture(t)
	f.options.Chat = &ChatOptions{Resolve: func(context.Context, string, string) (ChatRequest, error) {
		return ChatRequest{Service: "notion", Continuation: "Find the synthetic page"}, nil
	}}
	for range 2 {
		flow, err := f.StartChat(t.Context(), "owner", "saved-card")
		if err != nil || flow.ConnectionID == "" || flow.Method != SignIn {
			t.Fatalf("no-setup connection: %+v %v", flow, err)
		}
	}
	list, err := f.store.connections()
	if err != nil || len(list) != 1 {
		t.Fatalf("connections: %+v %v", list, err)
	}
	if list[0].Access != ReadOnly || list[0].Shell {
		t.Fatalf("new connection changed permissions: %+v", list[0])
	}
}

func TestChatCardConnectsAgainAfterItsConnectionWasRemoved(t *testing.T) {
	f := newFixture(t)
	f.options.Chat = &ChatOptions{
		Resolve: func(context.Context, string, string) (ChatRequest, error) {
			return ChatRequest{Service: "google", Continuation: "Find the synthetic meeting"}, nil
		},
		Resume: func(context.Context, string, string, string) error { return nil },
	}
	add := func() Connection {
		c, err := f.Add(t.Context(), Input{Service: "google", Values: map[string]string{"clientId": "synthetic-app", "clientSecret": "synthetic-secret"}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := add()
	if flow, err := f.StartChat(t.Context(), "owner", "card"); err != nil || flow.Status != "signin" {
		t.Fatalf("start: %+v %v", flow, err)
	}
	if err := f.Remove(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	if flow, err := f.ReadChat(t.Context(), "owner", "card"); err != nil || flow.ConnectionID != "" {
		t.Fatalf("read after removal: %+v %v", flow, err)
	}
	if flow, err := f.StartChat(t.Context(), "owner", "card"); err != nil || flow.Status != "setup" || flow.Step != "project" {
		t.Fatalf("connect after removal: %+v %v", flow, err)
	}
	// The finished card in an old chat stays finished once its connection is gone.
	second := add()
	if _, err := f.credentials.ModifyRecord(t.Context(), record(second.ID), func(*credentials.Record) (*credentials.Record, error) { return encodeGrantTest(), nil }); err != nil {
		t.Fatal(err)
	}
	if flow, err := f.StartChat(t.Context(), "owner", "card"); err != nil || flow.Status != "completed" {
		t.Fatalf("connected again: %+v %v", flow, err)
	}
	if err := f.Remove(t.Context(), second.ID); err != nil {
		t.Fatal(err)
	}
	if flow, err := f.ReadChat(t.Context(), "owner", "card"); err != nil || flow.Status != "completed" || flow.ConnectionID != "" {
		t.Fatalf("finished card: %+v %v", flow, err)
	}
}
