package host

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/harness/agent"
	"go-bot/harness/assembly"
	"go-bot/harness/schedule"
	sessionformat "go-bot/harness/session"
	"go-bot/internal/engineadapters/nativehost"
	"go-bot/internal/executor"
	"go-bot/internal/hostruntime"
	"go-bot/internal/httpapi"
	"go-bot/internal/modeldata"
	"go-bot/internal/sessionmeta"
	"go-bot/internal/team/domain"
	teamservice "go-bot/internal/team/service"
	teamfiles "go-bot/internal/team/store/files"
)

var workspaceShell = flag.Bool("team-workspace-shell", false, "verify Team cwd through the container shell")

func TestTeamSharedWorkspaceAndIndependentNativeJournals(t *testing.T) {
	root := t.TempDir()
	workspaceRoot := filepath.Join(root, "workspaces", "teams")
	metadata := &sessionmeta.Store{Root: sessionmeta.Directory(root)}
	claims := &sessionformat.ProcessClaims{}
	var builder assembly.NativeBuilder = backgroundTestBuilder{root: root}
	if *workspaceShell {
		realBuilder, err := executor.NewVerifiedBuilder("container")
		if err != nil {
			t.Fatal(err)
		}
		builder = realBuilder
	}
	build := func(sid, cwd, preset string) (*hostruntime.NativeRuntime, error) {
		if err := os.MkdirAll(cwd, 0700); err != nil {
			return nil, err
		}
		var seen sync.Map
		model := spacePresetModelFunc(func(_ context.Context, messages []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
			var input string
			for _, message := range messages {
				if message.Role == "user" && strings.HasPrefix(message.Content, "New external conversation messages:") {
					input = message.Content
				}
			}
			if _, loaded := seen.LoadOrStore(input, true); loaded {
				return modeldata.AssistantMessage{Content: "Finished"}, nil
			}
			marker, latest := "", -1
			for _, candidate := range []string{"write-group-marker", "write-private-marker", "present-report-marker", "shell-cwd-marker", "reviewer-marker", "after-reset-marker"} {
				if pos := strings.LastIndex(input, candidate); pos > latest {
					marker, latest = candidate, pos
				}
			}
			name, args := "", map[string]any{}
			switch {
			case marker == "write-group-marker":
				name, args = "writefile", map[string]any{"path": "report.txt", "content": "shared member report"}
			case marker == "write-private-marker":
				name, args = "writefile", map[string]any{"path": "private.txt", "content": "shared private file"}
			case marker == "present-report-marker":
				name, args = "present", map[string]any{"files": []map[string]string{{"path": filepath.Join(cwd, "report.txt")}}}
			case marker == "shell-cwd-marker" && *workspaceShell:
				name, args = "shellexecute", map[string]any{"command": "pwd > actual-cwd.txt", "timeout_seconds": 10}
			default:
				return modeldata.AssistantMessage{Content: "Finished"}, nil
			}
			raw, _ := json.Marshal(args)
			return modeldata.AssistantMessage{ToolCalls: []modeldata.ToolRequest{{ID: "workspace-operation", Name: name, Arguments: string(raw)}}}, nil
		})
		store := sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: cwd, Claim: claims.Acquire}
		return &hostruntime.NativeRuntime{Identity: assembly.NativeRuntimeIdentity{UserID: "test", SessionID: sid, Workspace: cwd, AgentPreset: preset}, Factory: assembly.NativeFactory{Presets: newHostPresetRegistry(), PresetToolProviders: map[string]assembly.NativePresetToolProvider{"space": newSpaceToolProvider(nil)}, Storage: executor.NativeFileStorage{Store: store, SessionID: sid}, Builder: builder, Model: model, Provider: "test", ModelID: "test", SystemPrompt: "Help", Limits: agent.Limits{MaxSteps: 4, MaxToolCalls: 4}, ContextSource: func(_ context.Context, id string) ([]agent.RuntimeContextSection, error) {
			record, err := metadata.Read(id)
			return []agent.RuntimeContextSection{{Name: "session-context", Text: record.Context.Text, Source: "builtin:session-context"}}, err
		}}}, nil
	}
	newNative := func() *hostruntime.NativeHost {
		native := &hostruntime.NativeHost{UserID: "test"}
		native.Build = func(sid string, resume bool) (*hostruntime.NativeRuntime, error) {
			cwd := defaultSessionWorkspace(root, sid)
			if resume {
				header, err := findHostSession(t.Context(), root, sid)
				if err != nil {
					return nil, err
				}
				cwd = header.CWD
			}
			return build(sid, cwd, "")
		}
		native.BuildInWorkspace = func(sid string, create schedule.TargetCreate) (*hostruntime.NativeRuntime, error) {
			return build(sid, create.CWD, create.AgentPreset)
		}
		return native
	}
	native := newNative()
	defer func() { _ = native.Close(context.Background()) }()
	coordinators := &coordinatorHosts{userID: "test", root: filepath.Join(root, ".dsh", "teams"), workspaceRoot: workspaceRoot, build: build, metadata: metadata, claim: claims.Acquire}
	defer coordinators.Close()
	store, err := teamfiles.Open(coordinators.root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bridge, _ := enginebridge.NewRegistry(&nativehost.Engine{ID: "native-default", Host: native, Metadata: metadata})
	service, err := teamservice.New(t.Context(), store, bridge, teamservice.WithCoordinator(coordinators.Open), teamservice.WithWorkspaceRoot(workspaceRoot))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	state, err := service.Create(teamservice.CreateInput{Name: "Shared", Bots: []teamservice.BotInput{{Name: "Writer", EngineRef: "native-default"}, {Name: "Reviewer", EngineRef: "native-default"}}})
	if err != nil {
		t.Fatal(err)
	}
	teamID := state.Team.ID
	cwd := filepath.Join(workspaceRoot, teamID)
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		t.Fatal("Team workspace not created", err)
	}
	var bots []string
	for id := range state.Bots {
		bots = append(bots, id)
	}
	var group string
	for id := range state.Conversations {
		group = id
	}
	direct, err := service.CreateDirect(teamID, bots[0])
	if err != nil {
		t.Fatal(err)
	}
	post := func(tid, cid, text string, targets []string) domain.Run {
		t.Helper()
		_, ids, err := service.Post(tid, cid, []domain.Block{{Type: "text", Text: text}}, targets)
		if err != nil || len(ids) != 1 {
			t.Fatal(ids, err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			st, _, err := service.Read(tid)
			if err != nil {
				t.Fatal(err)
			}
			run := st.Runs[ids[0]]
			if run.Terminal() {
				if run.Status != "completed" {
					t.Fatalf("execution failed: %+v", run)
				}
				return run
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("execution did not complete")
		return domain.Run{}
	}
	groupRun := post(teamID, group, "write-group-marker", []string{bots[0]})
	privateRun := post(teamID, direct.ID, "write-private-marker", nil)
	reviewerRun := post(teamID, group, "reviewer-marker", []string{bots[1]})
	coordinatorRun := post(teamID, group, "present-report-marker", nil)
	refs := map[string]bool{}
	for _, run := range []domain.Run{groupRun, privateRun, reviewerRun, coordinatorRun} {
		sid, err := nativehost.NativeSessionID(run.Ref.Session)
		if err != nil || refs[sid] {
			t.Fatal("execution sessions were reused", sid, err)
		}
		refs[sid] = true
		var header sessionformat.Header
		if run.BotID == domain.CoordinatorID {
			header, err = (sessionformat.FileStore{Root: filepath.Join(coordinators.root, teamID, "coordinator", "sessions"), ProjectCWD: cwd}).ReadHeader(t.Context(), sid)
		} else {
			header, err = findHostSession(t.Context(), root, sid)
		}
		if err != nil || header.CWD != cwd {
			t.Fatal("wrong session workspace", header.CWD, err)
		}
	}
	groupSID, _ := nativehost.NativeSessionID(groupRun.Ref.Session)
	groupArtifact, err := (sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: cwd}).ReadArtifact(t.Context(), groupSID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(groupArtifact.Events)
	if strings.Contains(string(raw), "write-private-marker") {
		t.Fatal("private context leaked into group execution")
	}
	for _, name := range []string{"report.txt", "private.txt"} {
		if _, err := os.Stat(filepath.Join(cwd, name)); err != nil {
			t.Fatal("file tool did not use shared workspace", err)
		}
	}
	// Public presentation uses the existing native tool and download handler.
	coordinatorSID, _ := nativehost.NativeSessionID(coordinatorRun.Ref.Session)
	cold := &coordinatorHosts{root: coordinators.root, workspaceRoot: workspaceRoot}
	presentations, err := cold.PresentationSessions(t.Context(), teamID)
	if err != nil || len(presentations) != 1 {
		t.Fatal(presentations, err)
	}
	handler := httpapi.NewNativePresentationHTTP(httpapi.NativePresentations{Workspace: func(ctx context.Context, tid, cid, sid string) (string, error) {
		return cold.PresentationWorkspace(ctx, tid, sid)
	}})
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/teams/"+teamID+"/conversations/"+group+"/sessions/"+coordinatorSID+"/files/content?path="+url.QueryEscape(filepath.Join(cwd, "report.txt")), nil)
	handler.ServeHTTP(response, request)
	if response.Code != 200 || response.Body.String() != "shared member report" {
		t.Fatal("native download failed", response.Code, response.Body.String())
	}
	// Reset changes execution context, preserving the Team directory and files.
	if err := service.Reset(teamID, group, bots[0]); err != nil {
		t.Fatal(err)
	}
	resetRun := post(teamID, group, "after-reset-marker", []string{bots[0]})
	if resetRun.Ref.Session == groupRun.Ref.Session {
		t.Fatal("reset reused execution context")
	}
	resetSID, _ := nativehost.NativeSessionID(resetRun.Ref.Session)
	header, err := findHostSession(t.Context(), root, resetSID)
	if err != nil || header.CWD != cwd {
		t.Fatal(header, err)
	}
	// Cold native resume recovers cwd and only that session's history from disk.
	if err := native.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	native = newNative()
	resumedEngine := &nativehost.Engine{ID: "native-default", Host: native, Metadata: metadata}
	resumed, err := resumedEngine.Resume(t.Context(), privateRun.Ref.Session)
	if err != nil {
		t.Fatal(err)
	}
	resumedSID, _ := nativehost.NativeSessionID(resumed.Ref())
	runtime, _ := native.Session(resumedSID)
	if runtime.Identity.Workspace != cwd {
		t.Fatal("resume changed workspace", runtime.Identity.Workspace)
	}
	if *workspaceShell {
		post(teamID, group, "shell-cwd-marker", nil)
		actual, err := os.ReadFile(filepath.Join(cwd, "actual-cwd.txt"))
		if err != nil || strings.TrimSpace(string(actual)) != cwd {
			t.Fatal("shell cwd differs", string(actual), err)
		}
	}
	other, err := service.Create(teamservice.CreateInput{Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workspaceRoot, other.Team.ID, "report.txt")); !os.IsNotExist(err) {
		t.Fatal("another Team inherited files", err)
	}
	page, err := listHostSessions(t.Context(), root, "", 50)
	if err != nil || len(page.Sessions) != 0 {
		t.Fatal("Team appeared in personal chats", page, err)
	}
	if _, err := os.Stat(filepath.Join(coordinators.root, teamID, "runtime")); !os.IsNotExist(err) {
		t.Fatal("old runtime directory exists", err)
	}
}
