package httpapi

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
	"kami/internal/topics"
)

// An App's own chat lasts as long as the App, with its title and topic.
func TestAnAppsChatIsListedAndStaysWithTheApp(t *testing.T) {
	root, chat, other := t.TempDir(), uuid.NewString(), uuid.NewString()
	store := sessionformat.FileStore{Root: filepath.Join(root, "sessions"), ProjectCWD: root, Claim: (&sessionformat.ProcessClaims{}).Acquire}
	chats := topicTestChats{store}
	for _, id := range []string{chat, other} {
		if err := chats.EnsureTopicChat(t.Context(), id, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	service := topics.New(memory.NewFolder(filepath.Join(root, "memory")), filepath.Join(root, "topics.json"), chats)
	topic, err := service.Create(t.Context(), "Travel")
	if err != nil {
		t.Fatal(err)
	}
	saved := 0
	host := &hostruntime.NativeHost{UserID: "test"}
	host.SaveArchive = func(context.Context, string) error { saved++; return nil }
	host.SaveTitle = func(string, string) error { saved++; return nil }
	host.List = func(ctx context.Context, _ string, _ int) (sessionformat.SessionListPage, error) {
		var page sessionformat.SessionListPage
		for _, id := range []string{chat, other} {
			header, err := store.ReadHeader(ctx, id)
			if err != nil {
				return page, err
			}
			page.Sessions = append(page.Sessions, header)
		}
		return page, nil
	}
	handler := NewNativeHostHTTP(host, NativeWorkerHTTPOptions{Topics: service,
		AppOfChat:        func(id string) (string, bool) { return "budget", id == chat },
		CanMoveTopicChat: func(context.Context, string) error { return nil }})
	call := func(method, path, body string) (int, string) {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequest(method, path, strings.NewReader(body)))
		return out.Code, out.Body.String()
	}
	if code, body := call("GET", "/v1/sessions", ""); code != 200 || strings.Count(body, `"app":"budget"`) != 1 {
		t.Fatal(code, body)
	}
	for _, c := range []struct{ method, path, body, want string }{
		{"DELETE", "/v1/sessions/" + chat, "", "app_chat_fixed"},
		{"PATCH", "/v1/sessions/" + chat, `{"topic":"` + topic.Slug + `"}`, "app_chat_fixed"},
		{"POST", "/v1/topics", `{"title":"Budget","sessionId":"` + chat + `"}`, "app_chat_fixed"},
		{"PUT", "/v1/sessions/" + chat + "/title", `{"title":"Money"}`, "app_chat_title_fixed"},
	} {
		if code, body := call(c.method, c.path, c.body); code != 409 || !strings.Contains(body, c.want) {
			t.Errorf("%s %s %s: %d %s", c.method, c.path, c.body, code, body)
		}
	}
	if saved != 0 {
		t.Fatal("a refused change was saved")
	}
	if code, body := call("PATCH", "/v1/sessions/"+other, `{"topic":"`+topic.Slug+`"}`); code != 200 {
		t.Fatal(code, body)
	}
}
