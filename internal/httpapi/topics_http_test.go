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
	handler := NewNativeHostHTTP(host, NativeWorkerHTTPOptions{Topics: service, CanMoveTopicChat: func(ctx context.Context, id string) error { _, err := chats.store.ReadHeader(ctx, id); return err }})
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequest(method, path, strings.NewReader(body)))
		if out.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, out.Code, out.Body)
		}
		return out
	}
	out := call("POST", "/v1/topics", `{"name":"Travel"}`, 201)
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
	call("PATCH", "/v1/topics/"+topic.Slug, `{"name":"Journeys"}`, 200)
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
	call("POST", "/v1/topics/from-chat", `{"sessionId":"`+side+`","name":"Trains"}`, 201)
	call("POST", "/v1/topics/from-chat", `{"sessionId":"`+uuid.NewString()+`","name":"Missing"}`, 404)
	call("PATCH", "/v1/sessions/"+side, `{"topic":""}`, 409)
	call("POST", "/v1/topics", `{"name":""}`, 400)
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
