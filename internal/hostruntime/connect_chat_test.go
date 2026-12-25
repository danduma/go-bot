package hostruntime

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"kami/internal/authorization"
	"kami/internal/connectors"
	"kami/internal/credentials"
)

func TestConnectedChatResumeUsesDurableInboxAcrossRestart(t *testing.T) {
	host, _ := lifecycleFileHost(t)
	id := uuid.NewString()
	if _, err := host.Activate(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	if err := host.StopSession(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	creds, err := credentials.Open(filepath.Join(dir, "credentials.yaml"), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer creds.Close()
	accepted := false
	options := connectors.Options{
		Path: filepath.Join(dir, "connectors.sqlite"), Credentials: creds, Authorization: authorization.New(creds),
		Chat: &connectors.ChatOptions{
			Resolve: func(context.Context, string, string) (connectors.ChatRequest, error) {
				return connectors.ChatRequest{Service: "google", Continuation: "Find synthetic meeting after sign-in."}, nil
			},
			Resume: func(ctx context.Context, session, delivery, text string) error {
				if err := host.DeliverOutcome(ctx, session, delivery, text, false); err != nil {
					return err
				}
				if !accepted {
					accepted = true
					return errors.New("synthetic interruption after durable acceptance")
				}
				return nil
			},
		},
	}
	s, err := connectors.Open(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	index := []string{}
	connection, err := s.Add(t.Context(), connectors.Input{Service: "google", Values: map[string]string{"clientId": "synthetic-client", "clientSecret": "synthetic-secret"}, Index: &index})
	if err != nil {
		s.Close()
		t.Fatal(err)
	}
	flow, err := s.StartChat(t.Context(), id, "saved-card")
	if err != nil || flow.Status != "signin" {
		s.Close()
		t.Fatalf("%+v %v", flow, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Only synthetic grant bytes are written. No real provider or sign-in is used.
	if _, err := creds.ModifyRecord(t.Context(), "connector/"+connection.ID, func(*credentials.Record) (*credentials.Record, error) {
		return &credentials.Record{Kind: "grant", Payload: []byte(`{"access":"synthetic-access","refresh":"synthetic-refresh"}`)}, nil
	}); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		s, err = connectors.Open(t.Context(), options)
		if err != nil {
			t.Fatal(err)
		}
		flow, err = s.StartChat(t.Context(), id, "saved-card")
		if attempt == 0 && err == nil {
			s.Close()
			t.Fatal("interruption not injected")
		}
		if attempt == 1 && (err != nil || flow.Status != "completed") {
			s.Close()
			t.Fatalf("%+v %v", flow, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		runtime, ok := host.Session(id)
		if !ok {
			t.Fatal("cold chat was not resumed")
		}
		waitNativeTurn(t, runtime, 1)
		if err := host.StopSession(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	artifact, err := host.ReadSession(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range artifact.Events {
		if event.Type == "user/message" && strings.Contains(string(event.Data), "Find synthetic meeting after sign-in.") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("original task delivered %d times", count)
	}
}
