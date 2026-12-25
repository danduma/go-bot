package assembly

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/memory"
	"kami/internal/testsupport/session"
)

const rememberedPreference = "日报用中文"

type memoryTurnModel struct {
	requests [][]agent.Message
}

func (m *memoryTurnModel) Complete(_ context.Context, messages []agent.Message, specs []agent.ToolSpec) (session.AssistantMessage, error) {
	m.requests = append(m.requests, messages)
	if len(m.requests) == 1 {
		return session.AssistantMessage{ToolCalls: []session.ToolRequest{{
			ID: "remember", Name: "memory",
			Arguments: `{"action":"save","place":"me","type":"Preference","body":"日报用中文"}`,
		}}}, nil
	}
	return session.AssistantMessage{Content: "done"}, nil
}

func (m *memoryTurnModel) Summarize(context.Context, []agent.Message, []agent.ToolSpec) (agent.SummaryResult, error) {
	return agent.SummaryResult{Text: "Previous work was discussed."}, nil
}

// Model adapters intentionally do not preserve internal Source metadata; the
// runtime-context preamble identifies the actual user-role snapshot on the wire.
func memoryRuntimeText(messages []agent.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role == "user" && strings.HasPrefix(m.Content, "Current runtime context.") {
			return m.Content
		}
	}
	return ""
}
func memorySystemContains(messages []agent.Message, text string) bool {
	for _, m := range messages {
		if m.Role == "system" && strings.Contains(m.Content, text) {
			return true
		}
	}
	return false
}

func saveNote(t *testing.T, folder *memory.Folder, note memory.Note) {
	t.Helper()
	if _, _, err := folder.Save(t.Context(), note, memory.Source{By: "test"}); err != nil {
		t.Fatal(err)
	}
}

func TestNativeMemoryUpdatesWithinTurnAndSurvivesCompaction(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := memory.NewFolder(dir)
	model := &memoryTurnModel{}
	factory := NativeFactory{
		Storage: &nativeTreeStorage{nativeMemoryStorage: &nativeMemoryStorage{}}, Builder: nativeTestBuilder{newContainerTestBuilder(t, t.TempDir())},
		Model: model, Provider: "test-provider", ModelID: "test-model", SystemPrompt: "Help with the user's task.",
		Limits: agent.Limits{MaxSteps: 4, MaxToolCalls: 4}, Memory: store, MemoryPlace: func(string) string { return "Main chat" },
	}
	identity := NativeRuntimeIdentity{UserID: "alice", SessionID: "native-memory", Workspace: "/workspace"}
	live, err := factory.Activate(ctx, identity)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()

	if _, err := live.Agent.RunTextTurn(ctx, "Remember my report preference. "+strings.Repeat("Report context to compact. ", 100)); err != nil {
		t.Fatal(err)
	}
	saved, err := store.Read(memory.PreferencesPath)
	if err != nil || !regexp.MustCompile(`resource: kami-session:native-memory#\d+\n`).Match(saved.Bytes()) || !strings.Contains(string(saved.Bytes()), "by: kami/test-model") || !strings.Contains(string(saved.Bytes()), "title: Main chat, 20") {
		t.Fatalf("the note does not say where it comes from: %s %v", saved.Bytes(), err)
	}
	if len(model.requests) != 2 || strings.Contains(memoryRuntimeText(model.requests[0]), rememberedPreference) || !strings.Contains(memoryRuntimeText(model.requests[1]), rememberedPreference) {
		t.Fatalf("preference did not appear in the second model step: %+v", model.requests)
	}
	if !memorySystemContains(model.requests[0], "You have persistent memory across sessions") || !memorySystemContains(model.requests[0], "The memory tool schema defines") {
		t.Fatal("initial model request did not include the persistent memory guidance")
	}
	snapshots := func() int {
		count := 0
		for _, e := range live.Session.DurableEvents() {
			var m struct{ Source struct{ Kind string } }
			if e.Type == "user/message" && json.Unmarshal(e.Data, &m) == nil && m.Source.Kind == "runtime-context" {
				count++
			}
		}
		return count
	}
	before := snapshots()
	if _, err := live.Agent.RunTextTurn(ctx, "Discuss next week's work."); err != nil {
		t.Fatal(err)
	}
	if snapshots() != before {
		t.Fatal("unchanged memory appended a duplicate runtime snapshot")
	}
	const updatedPreference = "日报使用中文并附摘要"
	saveNote(t, store, memory.Note{Path: memory.PreferencesPath, Body: updatedPreference})
	if _, err := live.Agent.RunTextTurn(ctx, "Use the changed saved preference."); err != nil {
		t.Fatal(err)
	}
	current := memoryRuntimeText(model.requests[len(model.requests)-1])
	if !strings.Contains(current, updatedPreference) || strings.Contains(current, rememberedPreference) {
		t.Fatal("replacement did not supersede the current memory snapshot")
	}
	if compacted, err := live.Agent.CompactNow(ctx); err != nil || !compacted {
		t.Fatalf("compact = %t, %v", compacted, err)
	}
	if _, err := live.Agent.RunTextTurn(ctx, "Continue after compaction."); err != nil {
		t.Fatal(err)
	}
	last := len(model.requests) - 1
	if !strings.Contains(memoryRuntimeText(model.requests[last]), updatedPreference) {
		t.Fatal("compaction lost current memory")
	}
	for _, message := range model.requests[last] {
		if message.Role == "tool" && message.ToolCallID == "remember" {
			t.Fatal("test did not compact away the original memory result")
		}
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	factory.Memory = memory.NewFolder(dir)
	if _, err := factory.Memory.Forget(ctx, "", []string{updatedPreference}); err != nil {
		t.Fatal(err)
	}
	resumed, err := factory.Resume(ctx, identity)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	if _, err := resumed.Agent.RunTextTurn(ctx, "Check my preferences."); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(memoryRuntimeText(model.requests[len(model.requests)-1]), updatedPreference) {
		t.Fatal("resumed session retained the deleted memory")
	}
	var systemEvents int
	for _, event := range resumed.Session.DurableEvents() {
		if event.Type == "system/message" {
			systemEvents++
		}
	}
	if systemEvents != 1 {
		t.Fatalf("memory updates rewrote system: events=%d, want only the initial system", systemEvents)
	}
	saveNote(t, factory.Memory, memory.Note{Place: "topics/work", Title: "Archive", Body: "Use the new archive directory."})
	fork, err := factory.ForkChild(ctx, identity, resumed, "native-memory-fork", "Check saved notes")
	if err != nil {
		t.Fatal(err)
	}
	defer fork.Close()
	if _, err := fork.Agent.RunTextTurn(ctx, "Use the saved archive location."); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(memoryRuntimeText(model.requests[len(model.requests)-1]), "Use the new archive directory.") {
		t.Fatal("fork did not read the current memory after inheriting the parent's history")
	}
	for _, request := range model.requests {
		for _, fact := range []string{rememberedPreference, updatedPreference, "Use the new archive directory."} {
			if memorySystemContains(request, fact) {
				t.Fatal("memory content was elevated to system", fact)
			}
		}
	}
}

// commitModel saves a meeting whose time names no zone.
type commitModel struct{ result string }

func (m *commitModel) Complete(_ context.Context, messages []agent.Message, _ []agent.ToolSpec) (session.AssistantMessage, error) {
	for _, message := range messages {
		if message.Role == "tool" && message.ToolCallID == "commit" {
			m.result = message.Content
			return session.AssistantMessage{Content: "done"}, nil
		}
	}
	return session.AssistantMessage{ToolCalls: []session.ToolRequest{{
		ID: "commit", Name: "memory",
		Arguments: `{"action":"save","type":"Commitment","title":"Client","body":"x","kind":"meeting","starts":"2027-03-13T10:30"}`,
	}}}, nil
}

func TestASavedDateIsComparedWithTheCalendar(t *testing.T) {
	model := &commitModel{}
	starts := time.Date(2027, 3, 13, 1, 0, 0, 0, time.UTC)
	factory := NativeFactory{
		Storage: &nativeTreeStorage{nativeMemoryStorage: &nativeMemoryStorage{}}, Builder: nativeTestBuilder{newContainerTestBuilder(t, t.TempDir())},
		Model: model, Provider: "test-provider", ModelID: "test-model", SystemPrompt: "Help with the user's task.",
		Limits: agent.Limits{MaxSteps: 4, MaxToolCalls: 4}, Memory: memory.NewFolder(t.TempDir()),
		MemoryCalendar: func(context.Context, time.Time, time.Time) ([]memory.Event, error) {
			return []memory.Event{{Item: "e1", Title: "Dentist", Starts: starts, Ends: starts.Add(time.Hour)}}, nil
		},
	}
	live, err := factory.Activate(t.Context(), NativeRuntimeIdentity{UserID: "alice", SessionID: "native-calendar", Workspace: "/workspace"})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	message := json.RawMessage(`{"id":"m1","role":"user","source":{"kind":"user","rpcId":"m1","clientTimeZone":"Asia/Tokyo"},"content":[{"type":"text","text":"Meet the client on 13 March at 10:30."}]}`)
	if _, err := live.Agent.AcceptMessage(t.Context(), message); err != nil {
		t.Fatal(err)
	}
	if _, _, err := live.Agent.RunNext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(model.result, "calendar:e1") {
		t.Errorf("the clash in the owner's time zone was not told: %s", model.result)
	}
}
