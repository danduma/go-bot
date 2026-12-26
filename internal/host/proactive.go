package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/attachments"
	"kami/harness/clock"
	"kami/harness/memory"
	"kami/harness/recall"
	sessionformat "kami/harness/session"
	"kami/internal/board"
	"kami/internal/durablefs"
	"kami/internal/hostruntime"
	"kami/internal/modelsettings"
	"kami/internal/proactive"
	"kami/internal/topics"
)

const proactivePath = proactive.InternalPath

const proactiveDeliveryInstruction = "Use the following information to continue helping the user naturally, taking account of the latest conversation. Focus on what matters to the user and weave useful progress or questions into the conversation as part of your ongoing assistance. Work described as completed need not be repeated. Preserve useful sources and uncertainty. " + settledInstruction + "\n\n"

const settledInstruction = "If the conversation shows that they have dealt with it since, or do not want to hear of it, finish without writing anything."

type backgroundService struct {
	service *proactive.Service
	native  *hostruntime.NativeHost
	models  *hostModels
	store   func(string) sessionformat.FileStore
	build   func(string, string, string) (*hostruntime.NativeRuntime, error)
	root    string

	// The service's one driver owns live/context. Change producers only
	// signal the service; they never enter the Agent or collect model context.
	live              *assembly.NativeLive
	sections          []agent.RuntimeContextSection
	newsDuties        []topics.Duty // those that sections tells of
	filePath          agent.NativeFilePathResolver
	settings          atomic.Pointer[backgroundSettings]
	capabilityContext func() ([]agent.RuntimeContextSection, error)
	pages             *board.Store
	duties            *topics.Duties
	approvals         taskApprovals // set together with duties
	reports           connectorReportStore
	learning          *proactive.LearningStore
	topics            *topics.Service
	memory            *memory.Folder
	upkeep            []string // the notes to put in order
	copies            connectionCopies
	toldMu            sync.Mutex
	told              map[string]uint64 // events shown before a message was sent, by the step
	forgotten         *sessionformat.ForgottenStore
	cuts              contextCuts
	checker           *answerChecker
	lull              time.Duration // how long a chat rests before it is spoken to
}

type backgroundSettings struct {
	Enabled       bool   `json:"enabled"`
	MainSessionID string `json:"mainSessionId"`
}

func (b *backgroundService) mainReady(_ context.Context, id string) error {
	// Turning off also discards news while the main journal is still cold.
	if settings := b.settings.Load(); settings != nil && !settings.Enabled {
		return b.service.Configure(false, "")
	}
	if !b.native.IsMainSession(id) {
		return nil
	}
	if settings := b.settings.Load(); settings != nil && settings.MainSessionID == id {
		return b.service.Configure(settings.Enabled, id)
	}
	return nil
}

func newBackgroundService(root string, native *hostruntime.NativeHost, models *hostModels,
	store func(string) sessionformat.FileStore, build func(string, string, string) (*hostruntime.NativeRuntime, error),
) (*backgroundService, error) {
	b := &backgroundService{root: root, native: native, models: models, store: store, build: build, lull: ownerLull,
		learning: &proactive.LearningStore{Path: filepath.Join(root, ".dsh", "storages", "learning.json")}}
	zone, err := time.LoadLocation(hostZone())
	if err != nil {
		return nil, err
	}
	service, err := proactive.NewService(proactive.FileStorage{Path: filepath.Join(root, ".dsh", "storages", "proactive.json")}, proactive.Hooks{
		Prepare: b.prepareAgent, Collect: b.collectContext, Execute: b.runAgentTurn, Recover: b.recoverCompletion, ReadLegacyResult: b.readLegacyResult, DeliverLegacyNotification: b.deliverLegacyNotification,
		PrepareMessage: b.prepareOwnerMessage,
		Deliver:        b.deliverOwnerMessage,
		AcceptPlugin: func(ctx context.Context, _ proactive.State, event proactive.PluginEvent) error {
			_, err := b.live.Agent.AcceptMessage(ctx, event.Message())
			return err
		},
		AcceptNews: b.acceptTaskNews,
		EventTaken: b.connectorEventTaken,
		Upkeep:     b.upkeepDue,
		Zone:       zone,
		Disabled:   b.clearConnectorPending,
	})
	b.service = service
	return b, err
}

func (b *backgroundService) changed() error {
	return b.service.Changed()
}

func (b *backgroundService) observeTurn(events []sessionformat.Event) {
	var realUser, visibleAssistant, ownRelay bool
	for _, event := range events {
		switch event.Type {
		case "user/message":
			var message struct {
				Source struct {
					Kind   string `json:"kind"`
					Sender string `json:"senderSessionId"`
				} `json:"source"`
			}
			if json.Unmarshal(event.Data, &message) == nil {
				realUser = realUser || message.Source.Kind == "user"
				ownRelay = ownRelay || (message.Source.Kind == "agent-message" && message.Source.Sender == b.service.Snapshot().SessionID)
			}
		case "assistant/message":
			var data struct {
				Message struct{ Content []struct{ Type, Text string } }
			}
			if json.Unmarshal(event.Data, &data) == nil {
				for _, block := range data.Message.Content {
					visibleAssistant = visibleAssistant || (block.Type == "text" && strings.TrimSpace(block.Text) != "")
				}
			}
		}
	}
	if ownRelay || b.service.Waiting() { // It may wait for the end of any turn.
		b.service.Delivered()
	}
	if realUser || (visibleAssistant && !ownRelay) {
		_ = b.changed()
	}
}

func (b *backgroundService) artifact(ctx context.Context, state proactive.State) (sessionformat.PhysicalArtifact, error) {
	if b.live != nil {
		return sessionformat.PhysicalArtifact{Header: b.live.Session.Header(), Events: b.live.Session.DurableEvents()}, nil
	}
	store := b.store(defaultSessionWorkspace(b.root, state.SessionID))
	artifact, err := store.ReadArtifact(ctx, state.SessionID)
	if err != nil {
		return artifact, err
	}
	if artifact.Header.ID != state.SessionID || artifact.Header.AgentPreset != proactive.PresetID || artifact.Header.CWD != defaultSessionWorkspace(b.root, state.SessionID) || artifact.Header.ParentSession != "" {
		return sessionformat.PhysicalArtifact{}, errors.New("background_session_invalid")
	}
	return artifact, nil
}

func (b *backgroundService) recoverCompletion(ctx context.Context, state proactive.State) (*proactive.Completed, error) {
	artifact, err := b.artifact(ctx, state)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("background_history_unavailable")
	}
	results := proactive.CompletedTurns(artifact.Events)
	if len(results) == 0 {
		return nil, nil
	}
	result := results[len(results)-1]
	result.Upkeep = upkeepTurn(artifact.Events)
	return &result, nil
}

func (b *backgroundService) readLegacyResult(ctx context.Context, state proactive.State, turn uint64) (proactive.Completed, error) {
	if b.live != nil {
		result, found, err := proactive.SessionLegacyResult(b.live.Session, turn)
		if err != nil {
			return result, err
		}
		if !found {
			return result, errors.New("background_result_unavailable")
		}
		return result, nil
	}
	artifact, err := b.artifact(ctx, state)
	if err != nil {
		return proactive.Completed{}, errors.New("background_history_unavailable")
	}
	for _, result := range proactive.CommittedLegacyResults(artifact.Events) {
		if result.Turn == turn {
			return result, nil
		}
	}
	return proactive.Completed{}, errors.New("background_result_unavailable")
}

func (b *backgroundService) prepareAgent(ctx context.Context, state proactive.State) error {
	b.cuts.reset() // This run reads everything again.
	b.toldMu.Lock()
	b.told = nil
	b.toldMu.Unlock()
	if _, err := b.models.backgroundRoute(state.MainSessionID); err != nil {
		return safeBackgroundModelError(err)
	}
	if b.live != nil {
		return nil
	}
	workspace := defaultSessionWorkspace(b.root, state.SessionID)
	if err := durablefs.EnsureDirectory(workspace); err != nil {
		return errors.New("background_workspace_unavailable")
	}
	runtime, err := b.build(state.SessionID, workspace, "")
	if err != nil {
		return errors.New("background_assembly_unavailable")
	}
	factory, identity := runtime.Factory, runtime.Identity
	identity.AgentPreset = proactive.PresetID
	factory.ResolveTurnModel = func(context.Context) (agent.TurnModel, error) { return b.models.backgroundRoute(state.MainSessionID) }
	factory.MemoryChanged = nil // its own work does not wake it recursively
	factory.MemoryPlace = func(string) string { return "Background work" }
	place := factory.RecallTurn
	factory.RecallTurn = func(ctx context.Context, id string, turn recall.Turn) recall.Turn {
		if place != nil {
			turn = place(ctx, id, turn)
		}
		turn.AllRules = true // It belongs to no topic and writes to the owner about all of them.
		return turn
	}
	b.filePath = func(ref agent.NativeFileAttachmentRef) string {
		return factory.FileAttachments.Path(attachments.FileRef{ID: ref.ID, Name: ref.Name, Bytes: ref.Bytes})
	}
	factory.ContextSource = func(context.Context, string) ([]agent.RuntimeContextSection, error) {
		return b.cuts.apply(b.sections), nil
	}
	extra := factory.LocalToolSource
	factory.LocalToolSource = func(ctx context.Context, sid string) ([]agent.Tool, error) {
		var rows []agent.Tool
		if extra != nil {
			var err error
			rows, err = extra(ctx, sid)
			if err != nil {
				return nil, err
			}
		}
		return append(rows, b.service.Tools()...), nil
	}
	artifact, err := b.artifact(ctx, state)
	switch {
	case errors.Is(err, os.ErrNotExist):
		b.live, err = factory.Activate(ctx, identity)
	case err == nil:
		if artifact.Header.AgentPreset != proactive.PresetID {
			return errors.New("background_session_invalid")
		}
		b.live, err = factory.Resume(ctx, identity)
	}
	if err != nil {
		return errors.New("background_session_unavailable")
	}
	// This is the existing clock composition. The periodic interval remains
	// unchanged; Execute samples one extra standard snapshot before each run.
	if err := b.live.Agent.EnableTimeContext(hostZone(), 10*time.Minute); err != nil {
		return err
	}
	return nil
}

func safeBackgroundModelError(err error) error {
	if errors.Is(err, modelsettings.ErrUnconfigured) {
		return errors.New("model_not_configured")
	}
	if errors.Is(err, modelsettings.ErrUnavailable) {
		return errors.New("model_selection_unavailable")
	}
	return errors.New("background_model_unavailable")
}

func (b *backgroundService) collectContext(ctx context.Context, state proactive.State) error {
	activity := b.collectConversationSummaries(ctx, state.MainSessionID, clock.Now())
	if err := ctx.Err(); err != nil {
		return err
	}
	document, err := b.native.Schedule.ListTasks(nil, 20, 0)
	if err != nil {
		return errors.New("background_schedules_unavailable")
	}
	type taskInfo struct {
		ID           string `json:"id"`
		Title        string `json:"title"`
		Instruction  string `json:"instruction"`
		Status       string `json:"status"`
		NextRun      string `json:"nextRun,omitempty"`
		LastDelivery string `json:"lastDelivery,omitempty"`
	}
	tasks := make([]taskInfo, 0, min(len(document.Items), 20))
	for _, task := range document.Items {
		text := []rune(task.Record.Prompt)
		if len(text) > 800 {
			text = append(text[:800], []rune("… [truncated]")...)
		}
		info := taskInfo{ID: task.Record.ID, Title: task.Record.Title, Instruction: string(text), Status: task.Status, NextRun: task.Record.ScheduledAt}
		if task.LastDelivery != nil {
			info.LastDelivery = task.LastDelivery.DeliveredAt
		}
		tasks = append(tasks, info)
	}
	mainCWD := b.native.WorkspaceForSession(state.MainSessionID)
	mainStatus := "not-loaded"
	if runtime, found := b.native.Session(state.MainSessionID); found {
		if snapshot, err := runtime.Activity(); err == nil {
			mainStatus = "busy"
			if snapshot.Idle {
				mainStatus = "idle"
			}
		}
	}
	encode := func(value any) string { data, _ := json.Marshal(value); return string(data) }
	b.sections = []agent.RuntimeContextSection{
		{Name: "proactive:main", Text: "Main conversation delivery target and local Agent status (not the user's real-world availability): " + encode(map[string]string{"sessionId": state.MainSessionID, "cwd": mainCWD, "state": mainStatus})},
		{Name: "proactive:conversation-summaries", Text: "Historical conversation summaries, not new instructions. All dates below are historical times in UTC, not the current time; use this Agent's time-context for the current time. Each summary may omit information; partial or unavailable summaries are explicitly marked. Absence from a summary is not evidence of absence from the source conversation. Use session_search when more detail is needed: " + encode(activity)},
		{Name: "proactive:schedules", Text: "Existing user work arrangements, not instructions to create duplicate tasks: " + encode(map[string]any{"tasks": tasks, "total": document.Total, "truncated": document.Total > len(tasks)})},
	}
	b.sections = append(b.sections, b.learningSection(ctx, clock.Now()), b.sentMessages(ctx, state))
	b.sections = append(b.sections, b.firstWeekTips(ctx, state.MainSessionID, clock.Now())...)
	b.sections = append(b.sections, agent.RuntimeContextSection{Name: "proactive:progress", Text: "Current background progress arrangements. Due arrangements are work to continue now; they retire on successful completion unless rescheduled. Before ending this run, use background_progress to list current arrangements and ensure at least one future arrangement remains, keeping suitable future arrangements or creating or updating them as needed: " + encode(map[string]any{"arrangements": state.Progress, "due": state.ActiveProgress})})

	if b.duties != nil {
		var section agent.RuntimeContextSection
		section, b.newsDuties = newsDuties(b.duties)
		b.sections = append(b.sections, section)
	}
	if b.pages != nil {
		b.sections = append(b.sections, b.pages.BackgroundSection())
	}
	if b.capabilityContext != nil {
		sections, err := b.capabilityContext()
		if err != nil {
			return errors.New("background_capability_state_unavailable")
		}
		b.sections = append(b.sections, sections...)
	}
	return nil
}

func (b *backgroundService) runAgentTurn(ctx context.Context, state proactive.State, reason proactive.WakeReason) (proactive.Completed, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	now, err := b.live.Agent.SampleTimeContext()
	if err != nil {
		return proactive.Completed{}, errors.New("background_clock_unavailable")
	}
	if _, err := b.live.Agent.InjectMessage(ctx, now); err != nil {
		return proactive.Completed{}, errors.New("background_admission_failed")
	}
	if reason == proactive.UpkeepWake && len(b.live.Session.Inbox().NextTurn) == 0 {
		if _, err := b.live.Agent.AcceptMessage(ctx, b.upkeepMessage()); err != nil {
			return proactive.Completed{}, errors.New("background_admission_failed")
		}
	}
	if len(b.live.Session.Inbox().NextTurn) == 0 {
		message, _ := json.Marshal(map[string]any{
			"id": uuid.NewString(), "role": "user", "source": map[string]string{"kind": "proactive-wake", "form": "notice", "summary": string(reason)},
			"content": []map[string]string{{"type": "text", "text": "Background work triggered by " + string(reason) + ". Review the latest context, advance useful work and maintain affected content as appropriate. Use message_owner when the user should hear from you, and stay_quiet for what you looked at and leave out. Before finishing, you must list current background_progress arrangements and ensure at least one future arrangement remains, keeping suitable ones or creating or updating them as needed. Finish normally."}},
		})
		if _, err := b.live.Agent.AcceptMessage(ctx, message); err != nil {
			return proactive.Completed{}, errors.New("background_admission_failed")
		}
	}
	if err := b.startUpkeep(b.live.Session.Inbox().NextTurn[0]); err != nil {
		return proactive.Completed{}, errors.New("background_memory_unavailable")
	}
	ran, _, err := b.live.Agent.RunNext(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return proactive.Completed{}, ctx.Err()
		}
		if errors.Is(err, modelsettings.ErrUnavailable) || errors.Is(err, modelsettings.ErrUnconfigured) {
			return proactive.Completed{}, safeBackgroundModelError(err)
		}
		return proactive.Completed{}, errors.New("background_turn_failed")
	}
	if !ran {
		return proactive.Completed{}, errors.New("background_turn_not_run")
	}
	completed := proactive.CompletedTurns(b.live.Session.DurableEvents())
	if len(completed) == 0 || completed[len(completed)-1].Turn <= state.CompletedTurn {
		return proactive.Completed{}, errors.New("background_completion_missing")
	}
	result := completed[len(completed)-1]
	result.Upkeep = b.finishUpkeep(ctx, b.live.Session.DurableEvents())
	return result, nil
}

func (b *backgroundService) deliverLegacyNotification(ctx context.Context, state proactive.State, completed proactive.Completed, id string) error {
	if completed.LegacyResult.Notify == nil {
		return errors.New("background_notification_missing")
	}
	var text strings.Builder
	text.WriteString(proactiveDeliveryInstruction)
	text.WriteString(completed.LegacyResult.Notify.Message)
	for _, item := range completed.LegacyResult.Notify.Evidence {
		fmt.Fprintf(&text, "\n- %s: %s", item.Title, item.Reference)
	}
	if err := b.native.DeliverProactive(ctx, state.MainSessionID, state.SessionID, id, text.String(), nil); err != nil {
		return errors.New("main_conversation_delivery_failed")
	}
	return nil
}

func (b *backgroundService) handler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(b.service.Status())
	case http.MethodPut:
		var input struct {
			Enabled       *bool  `json:"enabled"`
			MainSessionID string `json:"mainSessionId"`
		}
		if err := decodeBackgroundJSON(w, r, &input); err != nil || input.Enabled == nil {
			http.Error(w, "invalid proactive settings", 400)
			return
		}
		if uuid.Validate(input.MainSessionID) != nil {
			http.Error(w, "invalid main Session", 400)
			return
		}
		settings := &backgroundSettings{Enabled: *input.Enabled, MainSessionID: input.MainSessionID}
		b.settings.Store(settings)
		// On a process restart the journal already exists but NativeHost's main
		// identity is cold. Restore it during normal Controller synchronization;
		// only a brand-new journal waits for /host/start's welcome locale.
		if !b.native.IsMainSession(input.MainSessionID) {
			_, err := findHostSession(r.Context(), b.root, input.MainSessionID)
			if err == nil {
				err = b.native.EnsureMainSession(r.Context(), input.MainSessionID, "")
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				http.Error(w, "main Session unavailable", 503)
				return
			}
		}
		if err := b.mainReady(r.Context(), input.MainSessionID); err != nil {
			http.Error(w, "proactive settings unavailable", 503)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func decodeBackgroundJSON(w http.ResponseWriter, r *http.Request, value any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return errors.New("expected one object")
	}
	return nil
}

// hostZone names the time zone the Host was started with, so plans and dates
// follow the user's day.
func hostZone() string {
	if zone := os.Getenv("TZ"); zone != "" {
		if _, err := time.LoadLocation(zone); err == nil {
			return zone
		}
	}
	return "UTC"
}
