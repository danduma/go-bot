package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/schedule"
	sessionformat "kami/harness/session"
	"kami/harness/sessionsearch"
	"kami/harness/skills"
	"kami/harness/tools"
	"kami/internal/agentfs"
	"kami/internal/apps"
	"kami/internal/executor"
	"kami/internal/hostruntime"
	"kami/internal/modelsettings"
	"kami/internal/proactive"
	"kami/providers/model/mainmodel"
)

type backgroundTestBuilder struct{ root string }

func (b backgroundTestBuilder) BuildNative(_ context.Context, id assembly.NativeRuntimeIdentity, _ string) (assembly.Resources, error) {
	return assembly.Resources{Files: agentfs.ContainerView{DefaultWorkdir: id.Workspace}, Shell: backgroundTestShell{}, Skills: &skills.Registry{DSHHome: filepath.Join(b.root, ".dsh")}, DefaultWorkdir: id.Workspace}, nil
}

type backgroundTestShell struct{}

func (backgroundTestShell) Run(context.Context, string, string, int) (tools.ShellResult, error) {
	return tools.ShellResult{}, errors.New("test must not invoke a real shell")
}

type backgroundFixture struct {
	b         *backgroundService
	native    *hostruntime.NativeHost
	history   *sessionsearch.Index
	models    *hostModels
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan error
	closeOnce sync.Once
}

func newBackgroundFixture(t *testing.T, root, main, endpoint string, prepareMain ...bool) *backgroundFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	claims := &sessionformat.ProcessClaims{}
	store := func(cwd string) sessionformat.FileStore {
		return sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: cwd, Claim: claims.Acquire}
	}
	native := &hostruntime.NativeHost{UserID: "test", Mode: "host"}
	native.PrepareMain = func(ctx context.Context, id, locale string) error {
		return ensureMainJournal(ctx, root, id, locale, claims.Acquire)
	}
	native.WorkspaceForSession = func(id string) string { header, _ := findHostSession(ctx, root, id); return header.CWD }
	native.Archived = func(string) (bool, error) { return false, nil }
	native.ReadTitle = func(string) string { return "Conversation" }
	native.ReadSession = func(ctx context.Context, id string) (sessionformat.PhysicalArtifact, error) {
		header, err := findHostSession(ctx, root, id)
		if err != nil {
			return sessionformat.PhysicalArtifact{}, err
		}
		return store(header.CWD).ReadArtifact(ctx, id)
	}
	native.ReadSessionHeader = func(ctx context.Context, id string) (sessionformat.Header, error) {
		return findHostSession(ctx, root, id)
	}
	native.SessionLogInfo = func(id string) (os.FileInfo, error) {
		header, err := findHostSession(ctx, root, id)
		if err != nil {
			return nil, err
		}
		path, err := store(header.CWD).Path(id)
		if err != nil {
			return nil, err
		}
		return os.Stat(path)
	}
	native.List = func(ctx context.Context, cursor string, limit int) (sessionformat.SessionListPage, error) {
		return listHostSessions(ctx, root, cursor, limit)
	}
	var err error
	native.Schedule, err = schedule.NewHostService(schedule.FileStore{Path: filepath.Join(root, ".dsh", "storages", "schedule.json")}, native.PrepareSchedule, native.DeliverSchedule)
	if err != nil {
		t.Fatal(err)
	}
	if err := native.Schedule.Start(ctx); err != nil {
		t.Fatal(err)
	}
	models := &hostModels{base: mainmodel.Model{Transport: http.DefaultTransport}, snapshot: modelsettings.Snapshot{Catalog: modelsettings.Catalog{DefaultEndpointID: "test", Endpoints: map[string]modelsettings.Endpoint{"test": {Name: "Test", APIKey: "local-test-key", BaseURL: endpoint, Protocol: modelsettings.Responses, Models: []string{"test-model"}}}}}}

	history, err := sessionsearch.Open(ctx, filepath.Join(root, "index.sqlite"), "test", sessionsearch.Source{List: native.List, Snapshot: historySnapshot(native), Title: native.ReadTitle})
	if err != nil {
		t.Fatal(err)
	}
	var b *backgroundService
	presets := newHostPresetRegistry()
	build := func(id, cwd, preset string) (*hostruntime.NativeRuntime, error) {
		return &hostruntime.NativeRuntime{
			Factory: assembly.NativeFactory{Storage: executor.NativeFileStorage{Store: store(cwd), SessionID: id}, Builder: backgroundTestBuilder{root: root}, Model: models.base,
				PresetToolProviders: map[string]assembly.NativePresetToolProvider{"app": newAppToolProvider(nil)},
				Presets:             presets,
				ResolveTurnModel:    func(context.Context) (agent.TurnModel, error) { return models.backgroundRoute(main) }, ResolveSelectedModel: models.selected,
				Provider: "test", ModelID: "test-model", SystemPrompt: assembly.DefaultCoreSystemPrompt, Schedule: native.Schedule, SessionSearch: history, Limits: agent.Limits{MaxSteps: 8, MaxToolCalls: 16, MaxModelCalls: 16}},
			Identity: assembly.NativeRuntimeIdentity{UserID: "test", SessionID: id, Workspace: cwd, AgentPreset: preset}, HostOwnsSchedule: true,
			UserMessageAccepted: func() {
				if b != nil {
					_ = b.changed()
				}
			},
			TurnCommitted: func(events []sessionformat.Event) {
				if b != nil {
					b.observeTurn(events)
				}
			},
		}, nil
	}
	native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		cwd := defaultSessionWorkspace(root, id)
		if resume {
			header, err := findHostSession(ctx, root, id)
			if err != nil {
				return nil, err
			}
			cwd = header.CWD
		}
		return build(id, cwd, "")
	}
	b, err = newBackgroundService(root, native, models, store, build)
	if err != nil {
		t.Fatal(err)
	}
	native.MainReady = b.mainReady
	if len(prepareMain) == 0 || prepareMain[0] {
		if err := native.EnsureMainSession(ctx, main, "zh-CN"); err != nil {
			t.Fatal(err)
		}
	}
	fixture := &backgroundFixture{b: b, native: native, history: history, models: models, ctx: ctx, cancel: cancel, done: make(chan error, 1)}
	go func() { fixture.done <- b.service.Run(ctx) }()
	t.Cleanup(func() { fixture.close(t) })
	return fixture
}

func (f *backgroundFixture) close(t *testing.T) {
	f.closeOnce.Do(func() {
		f.cancel()
		if err := <-f.done; err != nil {
			t.Error(err)
		}
		stop, end := context.WithTimeout(context.Background(), 5*time.Second)
		defer end()
		_ = f.native.Close(stop)
		if f.b.live != nil {
			_ = f.b.live.Close()
		}
		_ = f.history.Close()
	})
}

func waitBackground(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatal("background condition did not settle")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func backgroundText(text string) []any {
	return []any{map[string]any{"type": "message", "id": uuid.NewString(), "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}}}}
}
func backgroundCall(name string, args any) []any {
	raw, _ := json.Marshal(args)
	return []any{map[string]any{"type": "function_call", "id": uuid.NewString(), "call_id": uuid.NewString(), "name": name, "arguments": string(raw)}}
}
func backgroundResponse(w http.ResponseWriter, output []any) {
	payload, _ := json.Marshal(map[string]any{"type": "response.completed", "response": map[string]any{"id": uuid.NewString(), "status": "completed", "output": output}})
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "event: response.completed\ndata: %s\n\n", payload)
}

func TestBackgroundPluginFactsUseOrdinaryInputWithoutConversationWindow(t *testing.T) {
	requests := make(chan string, 3)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- string(body)
		backgroundResponse(w, backgroundText("Processed available information."))
	}))
	defer backend.Close()
	main := uuid.NewString()
	f := newBackgroundFixture(t, t.TempDir(), main, backend.URL)
	if err := f.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool { return f.b.service.Snapshot().CompletedTurn == 1 })
	<-requests
	event := proactive.PluginEvent{EventInput: proactive.EventInput{Type: "review", Data: json.RawMessage(`{"pullRequest":123,"reviewState":"changes_requested"}`)}, Source: proactive.PluginSource{Kind: "plugin", PluginID: "github", InstanceID: "work"}}
	if receipt, err := f.b.service.Notify(event); err != nil || !receipt.Accepted {
		t.Fatalf("admit: %+v %v", receipt, err)
	}
	waitBackground(t, func() bool { state := f.b.service.Snapshot(); return state.CompletedTurn == 2 || state.LastError != "" })
	if state := f.b.service.Snapshot(); state.CompletedTurn != 2 {
		t.Fatalf("event run failed: %+v", state)
	}
	request := <-requests
	if !strings.Contains(request, "pullRequest") || !strings.Contains(request, "github") {
		t.Fatal("missing plugin facts or source")
	}
	if strings.Contains(request, `"name":"structured_output"`) || strings.Contains(request, "finish with structured_output") {
		t.Fatal("obsolete result contract still exposed")
	}
	// No progression is required and no repeated initial wake is manufactured.
	time.Sleep(30 * time.Millisecond)
	if f.b.service.Snapshot().CompletedTurn != 2 {
		t.Fatal("quiet completion without a timer spun")
	}
}

func TestBackgroundPresetCanSaveWorkWithoutPresentingOrNotifyingMain(t *testing.T) {
	var calls atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Tools []struct{ Name string } }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		names := map[string]bool{}
		for _, spec := range req.Tools {
			names[spec.Name] = true
		}
		for _, name := range []string{"writefile", "readfile", "shellexecute", "skill", "schedule_list", "schedule_view", "app", "background_progress", "message_owner", "stay_quiet"} {
			if !names[name] {
				t.Errorf("missing capability %s", name)
			}
		}
		for _, name := range []string{"present", "show_card", "askuserquestion", "ask_user_question", "create_goal", "subagent", "send_message", "schedule_create", "schedule_edit", "structured_output"} {
			if names[name] {
				t.Errorf("unexpected capability %s", name)
			}
		}
		if calls.Add(1) == 1 {
			backgroundResponse(w, backgroundCall("writefile", map[string]string{"path": "finding.txt", "content": "Verified research note."}))
		} else {
			backgroundResponse(w, backgroundText("Saved the note."))
		}
	}))
	defer backend.Close()
	root, main := t.TempDir(), uuid.NewString()
	f := newBackgroundFixture(t, root, main, backend.URL)
	if err := f.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool { return f.b.service.Snapshot().CompletedTurn == 1 })
	state := f.b.service.Snapshot()
	if data, err := os.ReadFile(filepath.Join(defaultSessionWorkspace(root, state.SessionID), "finding.txt")); err != nil || string(data) != "Verified research note." {
		t.Fatalf("note: %q %v", data, err)
	}
	artifact, err := f.b.artifact(f.ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range artifact.Events {
		if event.Type == "tool/result" && strings.Contains(string(event.Data), `"isError":true`) {
			t.Fatalf("tool failed: %s", event.Data)
		}
	}
	mainArtifact, err := f.native.ReadSession(f.ctx, main)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range mainArtifact.Events {
		if event.Type == "deliverables/presented" || (event.Type == "user/message" && strings.Contains(string(event.Data), "agent-message")) {
			t.Fatal("quiet work reached main")
		}
	}
	if calls.Load() != 2 || len(state.Progress) != 0 {
		t.Fatalf("calls=%d state=%+v", calls.Load(), state)
	}
}

func TestBackgroundHostRunsQuietThenTimedNotificationWithStandardContext(t *testing.T) {
	var calls, summaryCalls atomic.Int64
	var mu sync.Mutex
	var requests [][]byte
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "Summarize the conversation ABOVE as historical evidence") {
			summaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "summary", "status": "completed", "output": backgroundText("用户正在研究 AI 行业报告。")})
			return
		}
		var req struct{ Tools []struct{ Name string } }
		if err := json.Unmarshal(body, &req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		background := false
		for _, tool := range req.Tools {
			background = background || tool.Name == "background_progress"
		}
		if !background {
			backgroundResponse(w, backgroundText("这是已经核实的信息。"))
			return
		}
		mu.Lock()
		requests = append(requests, append([]byte(nil), body...))
		mu.Unlock()
		switch calls.Add(1) {
		case 1:
			backgroundResponse(w, backgroundCall("background_progress", map[string]string{"operation": "create", "at": time.Now().Add(250 * time.Millisecond).Format(time.RFC3339Nano), "purpose": "Continue investigating the report."}))
		case 2:
			backgroundResponse(w, backgroundText("Future work arranged quietly."))
		case 3:
			backgroundResponse(w, backgroundCall("message_owner", ownerMessage("AI 行业报告有一项已核实的新信息。", nil)))
		default:
			backgroundResponse(w, backgroundText("Main conversation informed."))
		}
	}))
	defer backend.Close()
	root, main := t.TempDir(), uuid.NewString()
	f := newBackgroundFixture(t, root, main, backend.URL)
	runtime, err := f.native.Activate(f.ctx, main, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.SubmitText(f.ctx, "我正在研究 AI 行业报告。"); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool {
		events, _ := runtime.DurableSessionEvents()
		for _, e := range events {
			if e.Type == "turn/end" {
				return true
			}
		}
		return false
	})
	out := httptest.NewRecorder()
	f.b.handler(out, httptest.NewRequest(http.MethodPut, proactivePath, strings.NewReader(`{"enabled":true,"mainSessionId":"`+main+`"}`)))
	if out.Code != 204 {
		t.Fatalf("configure: %d %s", out.Code, out.Body.String())
	}
	waitBackground(t, func() bool { return f.b.service.Snapshot().CompletedTurn == 2 })
	waitBackground(t, func() bool {
		events, _ := runtime.DurableSessionEvents()
		n := 0
		for _, e := range events {
			if e.Type == "turn/end" {
				n++
			}
		}
		return n == 2
	})
	state := f.b.service.Snapshot()
	if state.PendingChange || len(state.Progress) != 0 || state.LastError != "" {
		t.Fatalf("unexpected state %+v", state)
	}
	page, err := listHostSessions(f.ctx, root, "", 100)
	if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != main {
		t.Fatalf("internal session leaked: %+v %v", page, err)
	}
	if _, err := findHostSession(f.ctx, root, state.SessionID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("background publicly addressable: %v", err)
	}
	if summaryCalls.Load() != 2 || calls.Load() != 4 {
		t.Fatalf("summaries=%d calls=%d", summaryCalls.Load(), calls.Load())
	}
	mu.Lock()
	captured := append([][]byte(nil), requests...)
	mu.Unlock()
	for _, raw := range captured {
		if !strings.Contains(string(raw), "Time sampled while preparing turn") || !strings.Contains(string(raw), "用户正在研究 AI 行业报告") || !strings.Contains(string(raw), "historical times in UTC") {
			t.Fatalf("missing ordinary context: %s", raw)
		}
	}
	// Admission is idempotent even after the main Agent has consumed its inbox.
	events, _ := runtime.DurableSessionEvents()
	var relayID string
	for _, event := range events {
		if event.Type == "user/message" {
			var m struct {
				ID     string
				Source struct{ Kind string }
			}
			_ = json.Unmarshal(event.Data, &m)
			if m.Source.Kind == "agent-message" {
				relayID = m.ID
			}
		}
	}
	if relayID == "" {
		t.Fatal("no main message")
	}
	if err := f.native.DeliverProactive(f.ctx, main, state.SessionID, relayID, "Repeated delivery", nil); err != nil {
		t.Fatal(err)
	}
	events, _ = runtime.DurableSessionEvents()
	relays := 0
	for _, e := range events {
		if e.Type == "user/message" && strings.Contains(string(e.Data), `"kind":"agent-message"`) {
			relays++
		}
	}
	if relays != 1 {
		t.Fatalf("relays=%d", relays)
	}
	f.close(t)
	restored := newBackgroundFixture(t, root, main, backend.URL, false)
	response := httptest.NewRecorder()
	restored.b.handler(response, httptest.NewRequest(http.MethodPut, proactivePath, strings.NewReader(`{"enabled":true,"mainSessionId":"`+main+`"}`)))
	if response.Code != 204 {
		t.Fatalf("restore: %d %s", response.Code, response.Body.String())
	}
	waitBackground(t, func() bool { return restored.b.service.Status().Phase == "waiting" })
	after := restored.b.service.Snapshot()
	if after.SessionID != state.SessionID || after.CompletedTurn != 2 || len(after.Progress) != 0 || calls.Load() != 4 {
		t.Fatalf("restart repeated work: %+v calls=%d", after, calls.Load())
	}
}

func TestBackgroundMaintainsAppAndMergesConcurrentUserEdit(t *testing.T) {
	root := t.TempDir()
	store, err := apps.Open(filepath.Join(root, "apps.sqlite"), filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	row, err := store.Create(t.Context(), "Custom project board", "other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteRecords(t.Context(), row.ID, []apps.RecordMutation{{
		ChangeID: "initial", Operation: "put", Collection: "board", ID: "1",
		Value: json.RawMessage(`{"phase":"research","note":"initial"}`),
	}}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch calls.Add(1) {
		case 1:
			if !strings.Contains(string(body), "Apps are continuing work products too") {
				t.Error("App maintenance responsibility missing")
			}
			backgroundResponse(w, backgroundCall("app", map[string]any{
				"operation": "query", "id": row.ID,
				"query": "SELECT value FROM records WHERE collection=? AND id=? AND deleted=0",
				"args":  []any{"board", "1"},
			}))
		case 2:
			if _, err := store.WriteRecords(t.Context(), row.ID, []apps.RecordMutation{{
				ChangeID: "user", Operation: "patch", Collection: "board", ID: "1",
				Value: json.RawMessage(`{"note":"user edited this while background worked"}`),
			}}); err != nil {
				t.Error(err)
			}
			backgroundResponse(w, backgroundCall("app", map[string]any{
				"operation": "write", "id": row.ID,
				"changes": []apps.RecordMutation{{
					ChangeID: "background", Operation: "patch", Collection: "board", ID: "1",
					Value: json.RawMessage(`{"phase":"ready"}`),
				}},
			}))
		default:
			backgroundResponse(w, backgroundText("Updated the board, preserving the user's latest note."))
		}
	}))
	defer backend.Close()
	main := uuid.NewString()
	f := newBackgroundFixture(t, root, main, backend.URL)
	build := f.b.build
	f.b.build = func(id, cwd, preset string) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, cwd, preset)
		if err == nil {
			runtime.Factory.PresetToolProviders["app"] = newAppToolProvider(store)
		}
		return runtime, err
	}
	if err := f.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool { state := f.b.service.Snapshot(); return state.CompletedTurn == 1 || state.LastError != "" })
	if state := f.b.service.Snapshot(); state.LastError != "" {
		t.Fatalf("background failed: %+v", state)
	}
	data, err := store.GetRecord(t.Context(), row.ID, "board", "1")
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]string
	if err := json.Unmarshal(data.Value, &value); err != nil {
		t.Fatal(err)
	}
	if data.Position != 3 || value["phase"] != "ready" || value["note"] != "user edited this while background worked" || calls.Load() != 3 {
		t.Fatalf("lost user edit: %s calls=%d", data.Value, calls.Load())
	}
}
