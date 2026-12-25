package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/session"
	"kami/internal/executor"
	"kami/internal/hostruntime"
)

// A client gets the link of Kami's line with the marks, and never the Host's request for it.
func TestTheLinkOfALineAboutATopicReachesClients(t *testing.T) {
	root := t.TempDir()
	model := &marksModel{replies: []string{"Your flight is cancelled."}}
	store := sessionformat.FileStore{Root: filepath.Join(root, "sessions"), ProjectCWD: root, Claim: func(context.Context, string) (func(), error) { return func() {}, nil }}
	host := &hostruntime.NativeHost{UserID: "links", Mode: "docker"}
	host.Build = func(id string, _ bool) (*hostruntime.NativeRuntime, error) {
		return &hostruntime.NativeRuntime{
			Factory:  assembly.NativeFactory{Storage: executor.NativeFileStorage{Store: store, SessionID: id}, Builder: titleHTTPBuilder{root}, Model: model, Provider: "p", ModelID: "m", SystemPrompt: "Help.", Limits: agent.Limits{MaxSteps: 2, MaxToolCalls: 2}},
			Identity: assembly.NativeRuntimeIdentity{UserID: host.UserID, SessionID: id, Workspace: root},
		}, nil
	}
	defer host.Close(context.Background())
	reader := &sessionformat.FileHistoryReader{}
	host.ReadHistory = func(ctx context.Context, id string, q sessionformat.HistoryRequest) (sessionformat.HistoryWindow, error) {
		return reader.Read(ctx, store, id, q)
	}
	id := uuid.NewString()
	if _, err := host.Activate(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewNativeHostHTTP(host, NativeWorkerHTTPOptions{}))
	defer server.Close()
	link := sessionformat.MessageLink{Topic: "travel", Title: "Travel", SessionID: uuid.NewString(), MessageID: uuid.NewString(), Seq: 12}
	for range 2 { // Delivered again after a crash.
		if err := host.DeliverRelay(t.Context(), id, uuid.NewSHA1(uuid.NameSpaceOID, []byte("sender")).String(), uuid.NewSHA1(uuid.NameSpaceOID, []byte("message")).String(), "HOST-REQUEST", nil, map[string]any{"link": link}); err != nil {
			t.Fatal(err)
		}
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		response, err := server.Client().Get(server.URL + "/v1/sessions/" + id + "/transcript")
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Events []json.RawMessage
			Marks  map[string]chatMark
		}
		err = json.NewDecoder(response.Body).Decode(&page)
		response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatal(response.Status, err)
		}
		if len(page.Marks) == 0 && time.Now().Before(deadline) {
			continue
		}
		if len(page.Marks) != 1 {
			t.Fatalf("%+v", page.Marks)
		}
		for message, mark := range page.Marks {
			if message == "" || mark.Link == nil || *mark.Link != link {
				t.Fatalf("%s %+v", message, mark)
			}
		}
		return
	}
}
