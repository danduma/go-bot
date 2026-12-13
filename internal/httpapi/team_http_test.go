package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/internal/hostruntime"
	"go-bot/internal/team/domain"
	teamservice "go-bot/internal/team/service"
	teamfiles "go-bot/internal/team/store/files"
)

func TestAccountHostStreamMultiplexesAllTeamsWithoutExposingNativeSessions(t *testing.T) {
	_, service := teamAPI(t)
	host := &hostruntime.NativeHost{UserID: "owner"}
	server := httptest.NewServer(NewNativeHostHTTP(host, NativeWorkerHTTPOptions{TeamEvents: service.SubscribeAll, SessionVisible: func(string) bool { return false }}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/host/stream", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	scanner := bufio.NewScanner(response.Body)
	readTeam := func() teamservice.Event {
		t.Helper()
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var frame struct {
				SessionID string
				Type      string
				Data      teamservice.Event
			}
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &frame) != nil || frame.Type != "team.event" {
				continue
			}
			if frame.SessionID != "" {
				t.Fatal("Team event leaked a native session")
			}
			return frame.Data
		}
		t.Fatalf("Team event missing: %v", scanner.Err())
		return teamservice.Event{}
	}
	if event := readTeam(); event.Type != "resync" {
		t.Fatal(event)
	}
	for _, name := range []string{"first", "second"} {
		st, err := service.Create(teamservice.CreateInput{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		if event := readTeam(); event.Type != "changed" || event.TeamID != st.Team.ID {
			t.Fatalf("wrong Team route: %+v", event)
		}
	}
}

func TestPublicTeamIncludesSafeFailureWithoutNativeExecutionReference(t *testing.T) {
	st := domain.NewState(domain.Team{ID: "team"})
	st.Runs["run"] = domain.Run{ID: "run", Status: "blocked", Error: "Configure the engine.", FailureStage: "execute", Failure: &enginebridge.Error{Code: "configuration_required", Message: "Configure the engine.", Action: "configure_engine"}, Ref: &enginebridge.RunRef{Handle: "private-native-handle"}}
	raw, err := json.Marshal(publicTeam(st, 1))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "private-native-handle") || !strings.Contains(string(raw), `"failureStage":"execute"`) || !strings.Contains(string(raw), `"code":"configuration_required"`) {
		t.Fatalf("invalid public failure: %s", raw)
	}
}

// No execution implementation is needed to manage Teams and their public log.
type metadataOnlyEngine struct{ enginebridge.Engine }

func (metadataOnlyEngine) Describe() enginebridge.EngineDescriptor {
	return enginebridge.EngineDescriptor{ID: "fake", Kind: "fake", Version: 1, Features: enginebridge.Features{Resume: true, Inspect: true}}
}
func teamAPI(t *testing.T) (http.Handler, *teamservice.Service) {
	t.Helper()
	store, err := teamfiles.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := enginebridge.NewRegistry(metadataOnlyEngine{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := teamservice.New(context.Background(), store, registry)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); store.Close() })
	return NewTeamHTTP(s), s
}
func teamCall(t *testing.T, h http.Handler, method, path, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	if w.Code != status {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
	}
	return w
}
func TestTeamAPIKeepsBotIdentityAndPrivateConversationUnderTeam(t *testing.T) {
	h, s := teamAPI(t)
	w := teamCall(t, h, "POST", "/v1/teams", `{"name":"Design","bots":[]}`, 201)
	var view teamView
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	base := "/v1/teams/" + view.Team.ID
	teamCall(t, h, "POST", base+"/bots", `{"name":"Reviewer","identity":"a plain identity string","engineRef":"fake"}`, 201)
	w = teamCall(t, h, "GET", base, "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Bots) != 1 || view.Bots[0].Identity != "a plain identity string" || len(view.Conversations) != 1 {
		t.Fatal(view)
	}
	teamCall(t, h, "POST", base+"/conversations", `{"botId":"`+view.Bots[0].ID+`"}`, 201)
	group := ""
	for _, c := range view.Conversations {
		if c.Kind == "group" {
			group = c.ID
		}
	}
	path := base + "/conversations/" + group + "/messages"
	teamCall(t, h, "POST", path, `{"content":[{"type":"text","text":"a public message"}],"targets":[]}`, 201)
	st, _, err := s.Read(view.Team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Runs) != 1 {
		t.Fatal("ordinary group message must target the coordinator")
	}
	for _, run := range st.Runs {
		if run.BotID != domain.CoordinatorID {
			t.Fatal("wrong default recipient", run)
		}
	}
	teamCall(t, h, "POST", path, `{"content":[{"type":"text","text":"reject"}],"targets":["not-a-member"]}`, 400)
	teamCall(t, h, "POST", path, `{"content":[]} {}`, 400)
	other, err := s.Create(teamservice.CreateInput{Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	teamCall(t, h, "GET", "/v1/teams/"+other.Team.ID+"/conversations/"+group+"/messages", "", 404)
}
func TestTeamMessagePaginationDoesNotExposeExecutionHandles(t *testing.T) {
	h, s := teamAPI(t)
	st, err := s.Create(teamservice.CreateInput{Name: "Team"})
	if err != nil {
		t.Fatal(err)
	}
	var cid string
	for id := range st.Conversations {
		cid = id
	}
	_, err = s.Store().Update(st.Team.ID, func(st *domain.State) error {
		for i := 1; i <= 105; i++ {
			st.Messages[cid] = append(st.Messages[cid], domain.Message{ID: strings.Repeat("m", i), Seq: domain.Sequence(i), Origin: &domain.Origin{Ref: enginebridge.RunRef{Handle: "private-native-input"}}})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/teams/" + st.Team.ID + "/conversations/" + cid + "/messages"
	w := teamCall(t, h, "GET", path, "", 200)
	if strings.Contains(w.Body.String(), "private-native-input") {
		t.Fatal("client transcript exposed an engine reference")
	}
	var page struct {
		Messages []domain.Message
		Before   string
	}
	if err = json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 100 || page.Messages[0].Seq != 6 || page.Before != "6" {
		t.Fatal(page)
	}
	w = teamCall(t, h, "GET", path+"?before=6", "", 200)
	if err = json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 5 || page.Messages[0].Seq != 1 || page.Before != "" {
		t.Fatal(page)
	}
}
func TestPersonalChatAPIDoesNotOpenManagedExecutionSession(t *testing.T) {
	h := NewNativeHostHTTP(&hostruntime.NativeHost{}, NativeWorkerHTTPOptions{SessionVisible: func(string) bool { return false }})
	teamCall(t, h, "GET", "/v1/sessions/10000000-0000-4000-8000-000000000001/transcript", "", 404)
	teamCall(t, h, "POST", "/v1/sessions/10000000-0000-4000-8000-000000000001/messages", `{"content":"wrong entry"}`, 404)
}

func TestPublicResetAvailabilityDistinguishesLocalAndEngineQueues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		run     domain.Run
		allowed bool
	}{
		{"local queue", domain.Run{BotID: "a", ConversationID: "group", Status: "queued"}, true},
		{"engine queue", domain.Run{BotID: "a", ConversationID: "group", Status: "queued", Ref: &enginebridge.RunRef{}}, false},
		{"unconfirmed", domain.Run{BotID: "a", ConversationID: "group", Status: "unknown", Ref: &enginebridge.RunRef{}}, true},
		{"running", domain.Run{BotID: "a", ConversationID: "group", Status: "running"}, false},
		{"other bot", domain.Run{BotID: "b", ConversationID: "group", Status: "running"}, true},
		{"private chat", domain.Run{BotID: "a", ConversationID: "private", Status: "running"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := domain.NewState(domain.Team{ID: "team"})
			st.Bindings["binding"] = domain.Binding{ID: "binding", BotID: "a", ConversationID: "group", Epoch: 1}
			st.Runs["run"] = tc.run
			view := publicTeam(st, 1)
			if len(view.Bindings) != 1 || view.Bindings[0].ResetAllowed != tc.allowed {
				t.Fatalf("wrong reset availability: %+v", view.Bindings)
			}
		})
	}
}
