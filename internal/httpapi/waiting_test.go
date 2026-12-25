package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kami/harness/assembly"
	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
)

func TestOnlyPlainTextFromTheOwnerCountsAsTyped(t *testing.T) {
	typed := []string{}
	worker := &nativeHTTPWorker{done: make(chan struct{})}
	handler := NewNativeWorkerHTTP(worker, assembly.NativeRuntimeIdentity{SessionID: "root", Workspace: t.TempDir()},
		NativeWorkerHTTPOptions{OwnerTyped: func(chat, _, text string) { typed = append(typed, chat+": "+text) }})
	for _, target := range []string{"", "?from=card", "?replyTo=missing"} {
		request := httptest.NewRequest(http.MethodPost, "/v1/sessions/root/messages"+target, strings.NewReader(`{"content":"yes"}`))
		request.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(httptest.NewRecorder(), request)
	}
	if !slices.Equal(typed, []string{"root: yes"}) || len(worker.messages) != 2 {
		t.Fatal(typed, len(worker.messages))
	}
}

func TestQuestionsOfChatsThatAreNotLoadedAreReadOnce(t *testing.T) {
	root, reads := t.TempDir(), 0
	views := map[string]string{
		"asked":  `[{"callId":"1","questions":[{"id":"q","question":"Which day?"}],"turn":1,"step":1,"state":"continued"},{"callId":"2","questions":[],"turn":1,"step":1,"state":"open"}]`,
		"silent": `[]`, "damaged": `{`,
	}
	for id := range views {
		if err := os.WriteFile(filepath.Join(root, id), []byte("journal"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	host := &hostruntime.NativeHost{
		List: func(_ context.Context, cursor string, _ int) (sessionformat.SessionListPage, error) {
			if cursor == "" {
				return sessionformat.SessionListPage{Sessions: []sessionformat.Header{{ID: "damaged"}, {ID: "silent"}}, NextCursor: "silent"}, nil
			}
			return sessionformat.SessionListPage{Sessions: []sessionformat.Header{{ID: "asked"}}}, nil
		},
		SessionLogInfo: func(id string) (os.FileInfo, error) { return os.Stat(filepath.Join(root, id)) },
		ReadHistory: func(_ context.Context, id string, _ sessionformat.HistoryRequest) (sessionformat.HistoryWindow, error) {
			if id == "asked" {
				reads++
			}
			return sessionformat.HistoryWindow{Views: map[string]json.RawMessage{"userQuestions": json.RawMessage(views[id])}}, nil
		},
	}
	waiting := WaitingQuestions{Host: host}
	list := func() []ChatQuestion {
		t.Helper()
		out, err := waiting.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for range 2 {
		if got := list(); len(got) != 1 || got[0].SessionID != "asked" || got[0].Questions[0].Question != "Which day?" {
			t.Fatalf("%+v", got)
		}
	}
	if reads != 1 {
		t.Fatalf("read %d times", reads)
	}
	views["asked"] = `[]`
	if err := os.WriteFile(filepath.Join(root, "asked"), []byte("journal with an answer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("still waiting: %+v", got)
	}
}
