package host

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"go-bot/internal/httpapi"
	"go-bot/internal/team/domain"
	teamservice "go-bot/internal/team/service"
	teamfiles "go-bot/internal/team/store/files"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go-bot/enginebridge"
	"go-bot/harness/agent"
	"go-bot/harness/assembly"
	"go-bot/harness/session"
	"go-bot/internal/hostruntime"
	"go-bot/internal/modeldata"
	"go-bot/internal/sessionmeta"
)

func TestCoordinatorUsesIndependentHarnessRootAndResumes(t *testing.T) {
	root := t.TempDir()
	teamID := uuid.NewString()
	claims := &sessionformat.ProcessClaims{}
	if err := os.MkdirAll(sessionLogRoot(root), 0700); err != nil {
		t.Fatal(err)
	}
	calls := 0
	model := spacePresetModelFunc(func(_ context.Context, messages []agent.Message, specs []agent.ToolSpec) (modeldata.AssistantMessage, error) {
		calls++
		for _, spec := range specs {
			if spec.Name == "session_search" || spec.Name == "memory" || spec.Name == "subagent" {
				t.Error("coordinator inherited personal or child access", spec.Name)
			}
		}
		if calls == 2 {
			found := false
			for _, m := range messages {
				found = found || strings.Contains(m.Content, "first coordinator input")
			}
			if !found {
				t.Error("coordinator did not retain its history")
			}
		}
		return modeldata.AssistantMessage{Content: "Private coordinator final"}, nil
	})
	build := func(id, cwd, preset string) (*hostruntime.NativeRuntime, error) {
		return &hostruntime.NativeRuntime{Identity: assembly.NativeRuntimeIdentity{UserID: "test", SessionID: id, Workspace: cwd, AgentPreset: preset}, Factory: assembly.NativeFactory{Presets: newHostPresetRegistry(), Builder: backgroundTestBuilder{root: root}, Model: model, Provider: "test", ModelID: "test", SystemPrompt: "Coordinate", Limits: agent.Limits{MaxSteps: 3, MaxToolCalls: 3}}}, nil
	}
	newHosts := func() *coordinatorHosts {
		return &coordinatorHosts{userID: "test", root: filepath.Join(root, ".dsh", "teams"), workspaceRoot: filepath.Join(root, "workspaces", "teams"), build: build, metadata: &sessionmeta.Store{Root: sessionmeta.Directory(root)}, claim: claims.Acquire}
	}
	hosts := newHosts()
	session, err := hosts.Open(t.Context(), teamID, "group", nil, enginebridge.SessionOptions{Workspace: filepath.Join(root, "workspaces", "teams", teamID), Scope: "team-coordinator", Context: enginebridge.SessionContext{Text: "Coordinate this Team."}})
	if err != nil {
		t.Fatal(err)
	}
	ref := session.Ref()
	run := func(session enginebridge.Session, text string) {
		t.Helper()
		r, e := session.Submit(t.Context(), enginebridge.Input{Observations: []enginebridge.Observation{{SourceRef: uuid.NewString(), Author: enginebridge.Author{Kind: "user", Label: "User"}, Content: []enginebridge.ContentBlock{{Type: "text", Text: text}}}}})
		if e != nil {
			t.Fatal(e)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			state, e := session.Inspect(t.Context(), r)
			if e != nil {
				t.Fatal(e)
			}
			if state.Terminal() {
				if state.Execution != "completed" {
					t.Fatal(state)
				}
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("coordinator did not finish")
	}
	run(session, "first coordinator input")
	hosts.Close()
	paths := []string{}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == sessionformat.Filename {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantRoot := filepath.Join(root, ".dsh", "teams", teamID, "coordinator", "sessions")
	if len(paths) != 1 || !strings.HasPrefix(paths[0], wantRoot+string(os.PathSeparator)) {
		t.Fatal("coordinator journal used personal storage", paths)
	}
	page, err := listHostSessions(t.Context(), root, "", 50)
	if err != nil || len(page.Sessions) != 0 {
		t.Fatal("coordinator appeared in personal chats", page, err)
	}
	hosts = newHosts()
	defer hosts.Close()
	session, err = hosts.Open(t.Context(), teamID, "group", &ref, enginebridge.SessionOptions{Workspace: filepath.Join(root, "workspaces", "teams", teamID), Scope: "team-coordinator", Context: enginebridge.SessionContext{Text: "Coordinate this Team."}})
	if err != nil {
		t.Fatal(err)
	}
	if session.Ref() != ref {
		t.Fatal("coordinator context was recreated")
	}
	run(session, "second coordinator input")
}

func TestCoordinatorPresentIsLiveDurableAndNeverBecomesTeamAssets(t *testing.T) {
	root := t.TempDir()
	teamsRoot := filepath.Join(root, ".dsh", "teams")
	store, err := teamfiles.Open(teamsRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	claims := &sessionformat.ProcessClaims{}
	presented := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	path := ""
	model := spacePresetModelFunc(func(ctx context.Context, messages []agent.Message, specs []agent.ToolSpec) (modeldata.AssistantMessage, error) {
		for _, m := range messages {
			if m.Role == "tool" {
				close(presented)
				select {
				case <-ctx.Done():
					return modeldata.AssistantMessage{}, ctx.Err()
				case <-release:
				}
				return modeldata.AssistantMessage{Content: "private coordinator final"}, nil
			}
		}
		allowed := false
		for _, spec := range specs {
			allowed = allowed || spec.Name == "present"
		}
		if !allowed {
			return modeldata.AssistantMessage{}, fmt.Errorf("coordinator has no present tool")
		}
		args, _ := json.Marshal(map[string]any{"files": []map[string]string{{"path": path, "description": "Verified report"}}})
		return modeldata.AssistantMessage{ToolCalls: []modeldata.ToolRequest{{ID: "present-report", Name: "present", Arguments: string(args)}}}, nil
	})
	build := func(id, cwd, preset string) (*hostruntime.NativeRuntime, error) {
		path = filepath.Join(cwd, "report.txt")
		if err := os.WriteFile(path, []byte("report"), 0600); err != nil {
			return nil, err
		}
		return &hostruntime.NativeRuntime{Identity: assembly.NativeRuntimeIdentity{UserID: "test", SessionID: id, Workspace: cwd, AgentPreset: preset}, Factory: assembly.NativeFactory{Presets: newHostPresetRegistry(), Builder: backgroundTestBuilder{root: root}, Model: model, Provider: "test", ModelID: "test", SystemPrompt: "Coordinate", Limits: agent.Limits{MaxSteps: 3, MaxToolCalls: 3}}}, nil
	}
	newHosts := func() *coordinatorHosts {
		return &coordinatorHosts{userID: "test", root: teamsRoot, workspaceRoot: filepath.Join(root, "workspaces", "teams"), build: build, metadata: &sessionmeta.Store{Root: sessionmeta.Directory(root)}, claim: claims.Acquire}
	}
	hosts := newHosts()
	defer hosts.Close()
	bridge, _ := enginebridge.NewRegistry()
	service, err := teamservice.New(t.Context(), store, bridge, teamservice.WithCoordinator(hosts.Open), teamservice.WithWorkspaceRoot(filepath.Join(root, "workspaces", "teams")))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	state, err := service.Create(teamservice.CreateInput{Name: "Present team"})
	if err != nil {
		t.Fatal(err)
	}
	cid := ""
	for id, c := range state.Conversations {
		if c.Kind == "group" {
			cid = id
		}
	}
	_, runs, err := service.Post(state.Team.ID, cid, []domain.Block{{Type: "text", Text: "Deliver a report"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-presented:
	case <-time.After(5 * time.Second):
		t.Fatal("coordinator did not present")
	}
	records, err := hosts.PresentationSessions(t.Context(), state.Team.ID)
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
	found := false
	for _, event := range records[0].Events {
		found = found || event.Type == "deliverables/presented"
	}
	if !found {
		t.Fatal("native presentation missing")
	}
	live, _, _ := service.Read(state.Team.ID)
	if len(live.Messages[cid]) != 1 || live.Runs[runs[0]].Status == "completed" {
		t.Fatal("present became a Team message or waited for final completion")
	}
	main := &hostruntime.NativeHost{UserID: "test"}
	server := httptest.NewServer(httpapi.NewNativeHostHTTP(main, httpapi.NativeWorkerHTTPOptions{TeamEvents: service.SubscribeAll, PresentationSessions: hosts.StreamPresentationSessions, SessionVisible: func(string) bool { return false }}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/v1/host/stream", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	scanner := bufio.NewScanner(res.Body)
	notified := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "private coordinator final") {
			t.Fatal("private text leaked")
		}
		if strings.Contains(line, `"type":"team.presentation"`) {
			notified = true
			break
		}
	}
	if !notified {
		t.Fatal("shared SSE did not announce present", scanner.Err())
	}
	cancel()
	once.Do(func() { close(release) })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		live, _, _ = service.Read(state.Team.ID)
		if live.Runs[runs[0]].Status == "completed" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if live.Runs[runs[0]].Status != "completed" || len(live.Messages[cid]) != 1 {
		t.Fatal(live.Runs[runs[0]], live.Messages[cid])
	}
	service.Close()
	hosts.Close()
	cold := newHosts()
	defer cold.Close()
	records, err = cold.PresentationSessions(t.Context(), state.Team.ID)
	if err != nil || len(records) != 1 || len(cold.engines) != 0 {
		t.Fatal("cold read activated or lost coordinator", records, err)
	}
	if _, err := os.Stat(filepath.Join(teamsRoot, state.Team.ID, "assets")); !os.IsNotExist(err) {
		t.Fatal("Team assets directory created", err)
	}
}

// Account model-setting observers can synchronously call Wake during cleanup.
func TestColdCoordinatorDeletionAllowsSettingsObserversToReenter(t *testing.T) {
	root := t.TempDir()
	teamID, sid := uuid.NewString(), uuid.NewString()
	meta := &sessionmeta.Store{Root: sessionmeta.Directory(root)}
	if err := meta.Write(sessionmeta.Record{SessionID: sid, OwnerScope: "team-coordinator:" + teamID}); err != nil {
		t.Fatal(err)
	}
	h := &coordinatorHosts{root: filepath.Join(root, "teams"), userID: "test", metadata: meta}
	h.removeSettings = func(context.Context, []string) error { h.Wake(); return nil }
	done := make(chan error, 1)
	go func() { done <- h.Delete(t.Context(), teamID) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("coordinator cleanup deadlocked in a settings observer")
	}
	records, err := meta.ListScope("team-coordinator:" + teamID)
	if err != nil || len(records) != 0 {
		t.Fatal("coordinator metadata retained", records, err)
	}
}
