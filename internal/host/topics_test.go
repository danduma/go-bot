package host

import (
	"context"
	"encoding/json"
	"kami/internal/hostruntime"
	"kami/internal/modelsettings"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"kami/harness/memory"
	"kami/harness/session"
	"kami/internal/topics"
)

func topicFixture(t *testing.T) (string, *topics.Service) {
	t.Helper()
	root := t.TempDir()
	folder := memory.NewFolder(filepath.Join(root, "memory"))
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	service := topics.New(folder, filepath.Join(root, ".dsh", "storages", "topics.json"), topicChats{root: root, claim: (&sessionformat.ProcessClaims{}).Acquire})
	if err := service.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	return root, service
}

func TestTopicJournalsAndListingLifecycle(t *testing.T) {
	root, service := topicFixture(t)
	topic, err := service.Create(t.Context(), "A trip")
	if err != nil {
		t.Fatal(err)
	}
	child := uuid.NewString()
	// A quiet chat has no expiry, including one older than a year.
	store := sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: defaultSessionWorkspace(root, child), Claim: (&sessionformat.ProcessClaims{}).Acquire}
	journal, err := store.Create(t.Context(), sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: child, CreatedAt: 1, CWD: store.ProjectCWD})
	if err != nil {
		t.Fatal(err)
	}
	journal.Close()
	if err := service.MoveChat(t.Context(), child, topic.Slug); err != nil {
		t.Fatal(err)
	}
	visible := func(id string) bool {
		ok, err := service.ChatVisible(id)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	contains := func(id string) bool {
		t.Helper()
		cursor := ""
		for {
			page, err := listHostSessions(t.Context(), root, cursor, 1, visible)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range page.Sessions {
				if row.ID == id {
					return true
				}
			}
			if page.NextCursor == "" {
				return false
			}
			cursor = page.NextCursor
		}
	}
	if !contains(child) || !contains(topic.SessionID) {
		t.Fatal("topic chats missing")
	}
	if _, err := service.Archive(t.Context(), topic.Slug, true); err != nil {
		t.Fatal(err)
	}
	if contains(child) || contains(topic.SessionID) {
		t.Fatal("archived topic chats listed")
	}
	if _, err := findHostSession(t.Context(), root, child); err != nil {
		t.Fatal("archive deleted journal", err)
	}
	if _, err := service.Archive(t.Context(), topic.Slug, false); err != nil {
		t.Fatal(err)
	}
	if !contains(child) || !contains(topic.SessionID) {
		t.Fatal("restored topic chats missing")
	}
	if err := service.MoveChat(t.Context(), child, ""); err != nil {
		t.Fatal(err)
	}
	if slug, err := service.ChatTopic(child); err != nil || slug != "" {
		t.Fatal(slug, err)
	}
	if !contains(child) {
		t.Fatal("side chat disappeared")
	}
}

func TestTopicEnsurePreservesExistingChat(t *testing.T) {
	root, service := topicFixture(t)
	topic, err := service.Create(t.Context(), "Original")
	if err != nil {
		t.Fatal(err)
	}
	before, err := findHostSession(t.Context(), root, topic.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Rename(t.Context(), topic.Slug, "Renamed"); err != nil {
		t.Fatal(err)
	}
	if err := service.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, err := findHostSession(t.Context(), root, topic.SessionID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("journal replaced: %+v %+v %v", before, after, err)
	}
}

func TestTopicCreationRequestKeepsTopicThroughAccountModelSelection(t *testing.T) {
	store, _ := hostTestAccount(t)
	if err := store.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		state.Catalog = modelsettings.Catalog{DefaultEndpointID: "fixture", Endpoints: map[string]modelsettings.Endpoint{"fixture": {Name: "Fixture", BaseURL: "https://example.com/v1", APIKey: "fixture", Models: []string{"fixture"}}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	models := &hostModels{account: store}
	models.refresh()
	called := false
	h := &hostAccountHTTP{store: store, models: models, base: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			SessionID string `json:"sessionId"`
			Topic     string `json:"topic"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path != "/internal/host/sessions" || input.Topic != "travel" || uuid.Validate(input.SessionID) != nil {
			t.Fatalf("lost topic during creation: %+v", input)
		}
		called = true
		w.WriteHeader(201)
	})}
	out := httptest.NewRecorder()
	h.ServeHTTP(out, httptest.NewRequest("POST", "/v1/sessions", strings.NewReader(`{"topic":"travel"}`)))
	if out.Code != 201 || !called {
		t.Fatalf("create: %d %s", out.Code, out.Body)
	}
}

func TestFirstTopicMessageSelectsDefaultModel(t *testing.T) {
	root, service := topicFixture(t)
	topic, err := service.Get("travel")
	if err != nil {
		t.Fatal(err)
	}
	store, _ := hostTestAccount(t)
	if err := store.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		state.Catalog = modelsettings.Catalog{DefaultEndpointID: "fixture", Endpoints: map[string]modelsettings.Endpoint{"fixture": {Name: "Fixture", BaseURL: "https://example.com/v1", APIKey: "fixture", Models: []string{"fixture"}}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	models := &hostModels{account: store}
	models.refresh()
	native := &hostruntime.NativeHost{ReadSessionHeader: func(ctx context.Context, id string) (sessionformat.Header, error) {
		return findHostSession(ctx, root, id)
	}, Archived: func(string) (bool, error) { return false, nil }}
	h := &hostAccountHTTP{store: store, models: models, native: native, topics: service, base: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(202) })}
	out := httptest.NewRecorder()
	h.ServeHTTP(out, httptest.NewRequest("POST", "/v1/sessions/"+topic.SessionID+"/messages", strings.NewReader(`{"content":"hello"}`)))
	if out.Code != 202 || store.ModelSnapshot().Sessions[topic.SessionID].ModelID != "fixture" {
		t.Fatalf("first topic message: %d %s", out.Code, out.Body)
	}
}

func TestTopicTitleIsStoredAndRenameDoesNotRegenerate(t *testing.T) {
	root, service := topicFixture(t)
	topic, err := service.Create(t.Context(), "Trains")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Rename(t.Context(), topic.Slug, "Night trains"); err != nil {
		t.Fatal(err)
	}
	store := sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: defaultSessionWorkspace(root, topic.SessionID)}
	artifact, err := store.ReadArtifact(t.Context(), topic.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	var title sessionformat.SessionTitle
	for _, event := range artifact.Events {
		if event.Type == "session/title" {
			if err := json.Unmarshal(event.Data, &title); err != nil {
				t.Fatal(err)
			}
		}
	}
	if title.Title != "Night trains" || title.Source.Kind != "user" {
		t.Fatalf("fixed title = %+v", title)
	}
	before := len(artifact.Events)
	if err := service.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	artifact, err = store.ReadArtifact(t.Context(), topic.SessionID)
	if err != nil || len(artifact.Events) != before {
		t.Fatalf("repair repeated title: %d %d %v", before, len(artifact.Events), err)
	}
}
