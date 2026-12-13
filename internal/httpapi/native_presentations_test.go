package httpapi

import (
	"context"
	"encoding/json"
	"go-bot/harness/session"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCoordinatorPresentationUsesOrdinaryProjectionAndWorkspaceFiles(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "report.txt")
	if err := os.WriteFile(path, []byte("report body"), 0600); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(sessionformat.PresentedFiles{Turn: 1, CallID: "present", Files: []sessionformat.PresentedFile{{Path: path, Description: "Final report"}}})
	event := sessionformat.Event{Type: "deliverables/presented", Seq: 8, Time: 1234, Data: data}
	source := NativePresentations{Read: func(context.Context, string, string) ([]PresentationSession, error) {
		return []PresentationSession{{SessionID: "session", Events: []sessionformat.Event{{Type: "assistant/message", Data: json.RawMessage(`{"text":"private coordinator text"}`)}, event}}}, nil
	}, Workspace: func(context.Context, string, string, string) (string, error) { return root, nil }}
	handler := NewNativePresentationHTTP(source)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", "/v1/teams/team/conversations/group/presentations", nil))
	if response.Code != 200 || strings.Contains(response.Body.String(), "private coordinator text") {
		t.Fatal(response.Code, response.Body.String())
	}
	var body struct{ Presentations []PresentationEvent }
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Presentations) != 1 {
		t.Fatal(body)
	}
	var got sessionformat.Event
	_ = json.Unmarshal(body.Presentations[0].Event, &got)
	want, _ := publicChatEvent(event)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("coordinator diverged from ordinary present projection", got, want)
	}
	for _, test := range []struct {
		path   string
		status int
	}{{path, 200}, {filepath.Join(filepath.Dir(root), "outside"), 404}} {
		response = httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/v1/teams/team/conversations/group/sessions/session/files/content", nil)
		q := req.URL.Query()
		q.Set("path", test.path)
		req.URL.RawQuery = q.Encode()
		handler.ServeHTTP(response, req)
		if response.Code != test.status {
			t.Fatal(response.Code, response.Body.String())
		}
	}
}
