package host

import (
	"context"
	"encoding/json"
	"go-bot/enginebridge"
	"go-bot/harness/agent"
	"go-bot/harness/assembly"
	"go-bot/harness/session"
	"go-bot/internal/engineadapters/nativehost"
	"go-bot/internal/executor"
	"go-bot/internal/hostruntime"
	"go-bot/internal/modeldata"
	"go-bot/internal/sessionmeta"
	"go-bot/internal/team/domain"
	teamservice "go-bot/internal/team/service"
	teamfiles "go-bot/internal/team/store/files"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrivatePresentationsStayNativeAndIsolatedAfterResetAndColdRead(t *testing.T) {
	root := t.TempDir()
	store, err := teamfiles.Open(filepath.Join(root, ".dsh", "teams"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	metadata := &sessionmeta.Store{Root: sessionmeta.Directory(root)}
	claims := &sessionformat.ProcessClaims{}
	native := &hostruntime.NativeHost{UserID: "test"}
	defer native.Close(context.Background())
	native.WorkspaceForSession = func(id string) string { return filepath.Join(root, "workspaces", id) }
	disk := func(id string) sessionformat.FileStore {
		return sessionformat.FileStore{Root: filepath.Join(root, ".dsh", "sessions"), ProjectCWD: native.WorkspaceForSession(id), Claim: claims.Acquire}
	}
	native.ReadSession = func(ctx context.Context, id string) (sessionformat.PhysicalArtifact, error) {
		return disk(id).ReadArtifact(ctx, id)
	}
	native.Build = func(id string, _ bool) (*hostruntime.NativeRuntime, error) {
		cwd := native.WorkspaceForSession(id)
		if err := os.MkdirAll(cwd, 0700); err != nil {
			return nil, err
		}
		path := filepath.Join(cwd, "report.txt")
		if err := os.WriteFile(path, []byte("private report"), 0600); err != nil {
			return nil, err
		}
		model := spacePresetModelFunc(func(ctx context.Context, messages []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
			for _, message := range messages {
				if message.ToolCallID == "present" {
					return modeldata.AssistantMessage{Content: "Final text"}, nil
				}
			}
			args, _ := json.Marshal(map[string]any{"files": []map[string]string{{"path": path}}})
			return modeldata.AssistantMessage{ToolCalls: []modeldata.ToolRequest{{ID: "present", Name: "present", Arguments: string(args)}}}, nil
		})
		return &hostruntime.NativeRuntime{Identity: assembly.NativeRuntimeIdentity{UserID: "test", SessionID: id, Workspace: cwd}, Factory: assembly.NativeFactory{Storage: executor.NativeFileStorage{Store: disk(id), SessionID: id}, Builder: backgroundTestBuilder{root: root}, Model: model, Provider: "test", ModelID: "test", SystemPrompt: "Help", Limits: agent.Limits{MaxSteps: 3, MaxToolCalls: 3}}}, nil
	}
	engine := &nativehost.Engine{ID: "native-default", Host: native, Metadata: metadata}
	bridge, _ := enginebridge.NewRegistry(engine)
	service, err := teamservice.New(t.Context(), store, bridge)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	state, err := service.Create(teamservice.CreateInput{Name: "Native views", Bots: []teamservice.BotInput{{Name: "Reader", EngineRef: "native-default"}}})
	if err != nil {
		t.Fatal(err)
	}
	bot := ""
	for id := range state.Bots {
		bot = id
	}
	group := ""
	for id := range state.Conversations {
		group = id
	}
	direct, err := service.CreateDirect(state.Team.ID, bot)
	if err != nil {
		t.Fatal(err)
	}
	other, err := service.CreateDirect(state.Team.ID, bot)
	if err != nil {
		t.Fatal(err)
	}
	run := func(cid string) {
		t.Helper()
		targets := []string{}
		if cid == group {
			targets = []string{bot}
		}
		_, runs, err := service.Post(state.Team.ID, cid, []domain.Block{{Type: "text", Text: "Deliver a report"}}, targets)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			current, _, _ := service.Read(state.Team.ID)
			r := current.Runs[runs[0]]
			if r.Terminal() {
				if r.Status != "completed" {
					t.Fatal(r)
				}
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("native input did not complete")
	}
	run(group)
	run(direct.ID)
	if err := service.Reset(state.Team.ID, direct.ID, bot); err != nil {
		t.Fatal(err)
	}
	run(direct.ID)
	coordinators := &coordinatorHosts{root: store.Root(), workspaceRoot: filepath.Join(root, "workspaces", "teams")}
	records, err := conversationPresentations(t.Context(), service, coordinators, native, state.Team.ID, direct.ID)
	if err != nil || len(records) != 2 {
		t.Fatal(records, err)
	}
	if _, err := privatePresentationWorkspace(t.Context(), service, native, state.Team.ID, other.ID, records[0].SessionID); !os.IsNotExist(err) {
		t.Fatal("another private chat could read these files", err)
	}
	groupRecords, err := conversationPresentations(t.Context(), service, coordinators, native, state.Team.ID, group)
	if err != nil || len(groupRecords) != 0 {
		t.Fatal("member group presents entered group view", groupRecords, err)
	}
	sources := nativePresentationSources(root, native, coordinators)
	if len(sources) != 2 {
		t.Fatal("group member included in private presentation sources", len(sources))
	}
	service.Close()
	if err := native.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	cold := &hostruntime.NativeHost{UserID: "test", ReadSession: native.ReadSession, WorkspaceForSession: native.WorkspaceForSession}
	records, err = conversationPresentations(t.Context(), service, coordinators, cold, state.Team.ID, direct.ID)
	if err != nil || len(records) != 2 {
		t.Fatal("cold history lost private presentations", records, err)
	}
}
