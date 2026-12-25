package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/memory"
	"kami/harness/session"
	"kami/internal/executor"
	"kami/internal/hostruntime"
	"kami/internal/topics"
)

type topicTestChats struct{ store sessionformat.FileStore }

func (c topicTestChats) EnsureTopicChat(ctx context.Context, id, title, slug string) error {
	if _, err := c.store.ReadHeader(ctx, id); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	journal, err := c.store.Create(ctx, sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: id, CreatedAt: 1, CWD: c.store.ProjectCWD})
	if err != nil {
		return err
	}
	return journal.Close()
}

func TestTopicsHTTPRealNotesAndChats(t *testing.T) {
	root := t.TempDir()
	chats := topicTestChats{sessionformat.FileStore{Root: filepath.Join(root, "sessions"), ProjectCWD: root, Claim: (&sessionformat.ProcessClaims{}).Acquire}}
	service := topics.New(memory.NewFolder(filepath.Join(root, "memory")), filepath.Join(root, "topics.json"), chats)
	host := &hostruntime.NativeHost{}
	handler := NewNativeHostHTTP(host, NativeWorkerHTTPOptions{Topics: service, Duties: testDuties(t, service, root, nil), CanMoveTopicChat: func(ctx context.Context, id string) error { _, err := chats.store.ReadHeader(ctx, id); return err }})
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequest(method, path, strings.NewReader(body)))
		if out.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, out.Code, out.Body)
		}
		return out
	}
	out := call("POST", "/v1/topics", `{"title":"Travel"}`, 201)
	var topic topics.Topic
	if err := json.Unmarshal(out.Body.Bytes(), &topic); err != nil {
		t.Fatal(err)
	}
	if topic.Slug == "" || uuid.Validate(topic.SessionID) != nil {
		t.Fatal(topic)
	}
	if _, err := chats.store.ReadHeader(t.Context(), topic.SessionID); err != nil {
		t.Fatal(err)
	}
	call("PATCH", "/v1/topics/"+topic.Slug, `{"title":"Journeys"}`, 200)
	updated, err := service.Get(topic.Slug)
	if err != nil || updated.Title != "Journeys" {
		t.Fatal(updated, err)
	}
	side := uuid.NewString()
	if err := chats.EnsureTopicChat(t.Context(), side, "", ""); err != nil {
		t.Fatal(err)
	}
	call("PATCH", "/v1/sessions/"+side, `{"topic":"`+topic.Slug+`"}`, 200)
	if got, err := service.ChatTopic(side); err != nil || got != topic.Slug {
		t.Fatal(got, err)
	}
	call("PATCH", "/v1/topics/"+topic.Slug, `{"archived":true}`, 200)
	if visible, err := service.ChatVisible(side); err != nil || visible {
		t.Fatal(visible, err)
	}
	call("PATCH", "/v1/sessions/"+side, `{"topic":""}`, 200)
	if visible, err := service.ChatVisible(side); err != nil || !visible {
		t.Fatal(visible, err)
	}
	call("PATCH", "/v1/sessions/"+side, `{"topic":"`+topic.Slug+`"}`, 200)
	call("PATCH", "/v1/topics/"+topic.Slug, `{"archived":false}`, 200)
	call("PATCH", "/v1/sessions/"+side, `{"topic":""}`, 200)
	if got, err := service.ChatTopic(side); err != nil || got != "" {
		t.Fatal(got, err)
	}
	call("PATCH", "/v1/sessions/"+side, `{}`, 400)
	out = call("POST", "/v1/topics", `{"title":"Trains","sessionId":"`+side+`"}`, 201)
	var promoted topics.Topic
	if err := json.Unmarshal(out.Body.Bytes(), &promoted); err != nil || promoted.SessionID != side || promoted.Title != "Trains" {
		t.Fatal(promoted, err)
	}
	call("POST", "/v1/topics", `{"title":"Again","sessionId":"`+side+`"}`, 409)
	call("POST", "/v1/topics", `{"title":"Missing","sessionId":"`+uuid.NewString()+`"}`, 404)
	call("POST", "/v1/topics", `{"title":"Invalid","sessionId":"trains"}`, 400)
	call("PATCH", "/v1/sessions/"+side, `{"topic":""}`, 409)
	call("POST", "/v1/topics", `{"title":" "}`, 400)
	call("PATCH", "/v1/topics/"+promoted.Slug, `{"title":""}`, 400)
	note, err := os.ReadFile(filepath.Join(root, "memory", promoted.Path))
	if err != nil || !strings.Contains(string(note), side) {
		t.Fatalf("note: %s %v", note, err)
	}
	for range 2 { // A repeated request is not an error.
		call("DELETE", "/v1/topics/"+promoted.Slug, "", 204)
		if archived, err := service.Get(promoted.Slug); err != nil || !archived.Archived {
			t.Fatal(archived, err)
		}
	}
	if visible, err := service.ChatVisible(side); err != nil || visible {
		t.Fatal(visible, err)
	}
	if _, err := os.Stat(filepath.Join(root, "memory", promoted.Path)); err != nil {
		t.Fatal("archiving removed the note", err)
	}
	if _, err := chats.store.ReadHeader(t.Context(), side); err != nil {
		t.Fatal("archiving removed the chat", err)
	}
	if out := call("GET", "/v1/topics", "", 200); strings.Contains(out.Body.String(), side) {
		t.Fatal("archived topic listed", out.Body)
	}
	call("PATCH", "/v1/topics/"+promoted.Slug, `{"archived":false}`, 200)
	if visible, err := service.ChatVisible(side); err != nil || !visible {
		t.Fatal(visible, err)
	}
	call("DELETE", "/v1/topics/missing", "", 404)
	call("GET", "/v1/topics?archived=true", "", 200)
}

func TestCreateChatInTopicAndListMembership(t *testing.T) {
	root := t.TempDir()
	store := sessionformat.FileStore{Root: filepath.Join(root, "sessions"), ProjectCWD: root, Claim: (&sessionformat.ProcessClaims{}).Acquire}
	service := topics.New(memory.NewFolder(filepath.Join(root, "memory")), filepath.Join(root, "topics.json"), topicTestChats{store})
	topic, err := service.Create(t.Context(), "Travel")
	if err != nil {
		t.Fatal(err)
	}
	host := &hostruntime.NativeHost{UserID: "topics-test"}
	host.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		return &hostruntime.NativeRuntime{Factory: assembly.NativeFactory{Storage: executor.NativeFileStorage{Store: store, SessionID: id}, Builder: titleHTTPBuilder{root}, Model: titleHTTPModel{}, Provider: "p", ModelID: "m", SystemPrompt: "Help.", Limits: agent.Limits{MaxSteps: 2, MaxToolCalls: 2}}, Identity: assembly.NativeRuntimeIdentity{UserID: host.UserID, SessionID: id, Workspace: root}}, nil
	}
	t.Cleanup(func() {
		if err := host.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	handler := NewNativeHostHTTP(host, NativeWorkerHTTPOptions{Topics: service})
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, httptest.NewRequest("POST", "/v1/sessions", strings.NewReader(`{"topic":"`+topic.Slug+`"}`)))
	if out.Code != 201 {
		t.Fatalf("create: %d %s", out.Code, out.Body)
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if got, err := service.ChatTopic(created.SessionID); err != nil || got != topic.Slug {
		t.Fatal(got, err)
	}
	if _, err := store.ReadHeader(t.Context(), created.SessionID); err != nil {
		t.Fatal(err)
	}
	host.List = func(ctx context.Context, _ string, _ int) (sessionformat.SessionListPage, error) {
		page := sessionformat.SessionListPage{}
		for _, id := range []string{topic.SessionID, created.SessionID} {
			header, err := store.ReadHeader(ctx, id)
			if err != nil {
				return page, err
			}
			page.Sessions = append(page.Sessions, header)
		}
		return page, nil
	}
	out = httptest.NewRecorder()
	handler.ServeHTTP(out, httptest.NewRequest("GET", "/v1/sessions", nil))
	var page UserSessionPage
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &page) != nil || len(page.Sessions) != 2 {
		t.Fatalf("list: %d %s", out.Code, out.Body)
	}
	if page.Sessions[0].Topic != topic.Slug || !page.Sessions[0].TopicChat || page.Sessions[1].Topic != topic.Slug || page.Sessions[1].TopicChat {
		t.Fatal(page)
	}
	if _, err := service.Archive(t.Context(), topic.Slug, true); err != nil {
		t.Fatal(err)
	}
	out = httptest.NewRecorder()
	handler.ServeHTTP(out, httptest.NewRequest("POST", "/v1/sessions", strings.NewReader(`{"topic":"`+topic.Slug+`"}`)))
	if out.Code != 409 {
		t.Fatalf("created in archived topic: %d %s", out.Code, out.Body)
	}
}

func TestTopicMainChatIsArchivedOnlyWithItsTopic(t *testing.T) {
	root := t.TempDir()
	store := sessionformat.FileStore{Root: filepath.Join(root, "sessions"), ProjectCWD: root, Claim: (&sessionformat.ProcessClaims{}).Acquire}
	service := topics.New(memory.NewFolder(filepath.Join(root, "memory")), filepath.Join(root, "topics.json"), topicTestChats{store})
	topic, err := service.Create(t.Context(), "Travel")
	if err != nil {
		t.Fatal(err)
	}
	child := uuid.NewString()
	if err := (topicTestChats{store}).EnsureTopicChat(t.Context(), child, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := service.MoveChat(t.Context(), child, topic.Slug); err != nil {
		t.Fatal(err)
	}
	marker := func(id string) string { return filepath.Join(root, "archived-"+id) }
	host := &hostruntime.NativeHost{
		Archived: func(id string) (bool, error) {
			_, err := os.Stat(marker(id))
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			return err == nil, err
		},
		SaveArchive: func(_ context.Context, id string) error { return os.WriteFile(marker(id), nil, 0600) },
	}
	handler := NewNativeHostHTTP(host, NativeWorkerHTTPOptions{Topics: service})
	call := func(path string, want int) string {
		t.Helper()
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequest("DELETE", path, nil))
		if out.Code != want {
			t.Fatalf("DELETE %s: %d %s", path, out.Code, out.Body)
		}
		return out.Body.String()
	}
	for _, query := range []string{"", "?stopActivity=true"} {
		if body := call("/v1/sessions/"+topic.SessionID+query, 409); !strings.Contains(body, "topic_chat_fixed") {
			t.Fatal(body)
		}
	}
	if archived, err := host.Archived(topic.SessionID); err != nil || archived {
		t.Fatal("the topic lost its chat", archived, err)
	}
	call("/v1/sessions/"+child, 204) // Other chats in the topic can still be deleted.
	call("/v1/topics/"+topic.Slug, 204)
	if got, err := service.Get(topic.Slug); err != nil || !got.Archived {
		t.Fatal(got, err)
	}
}
