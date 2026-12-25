package assembly

import (
	"context"
	"encoding/json"
	"fmt"
	sessionformat "kami/harness/session"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/memory"
	"kami/harness/recall"
	"kami/internal/testsupport/session"
)

type recallCheckingModel struct {
	requests  [][]agent.Message
	summaries [][]agent.Message
	read      bool
	onFirst   func(context.Context) error
	readCall  *session.ToolRequest
}

func (m *recallCheckingModel) Complete(ctx context.Context, messages []agent.Message, _ []agent.ToolSpec) (session.AssistantMessage, error) {
	// Providers require a result for every retained call, including an expired read.
	pending := map[string]bool{}
	for _, msg := range messages {
		for _, call := range msg.ToolCalls {
			pending[call.ID] = true
		}
		if msg.Role == "tool" {
			delete(pending, msg.ToolCallID)
		}
	}
	if len(pending) > 0 {
		return session.AssistantMessage{}, fmt.Errorf("unpaired calls: %v", pending)
	}
	if agent.ModelCallOptionsFromContext(ctx).Purpose == "compaction" {
		m.summaries = append(m.summaries, messages)
		return session.AssistantMessage{Content: "The owner discussed a plan and got an answer."}, nil
	}
	m.requests = append(m.requests, messages)
	if !m.read {
		if m.onFirst != nil {
			if err := m.onFirst(ctx); err != nil {
				return session.AssistantMessage{}, err
			}
		}
		m.read = true
		if m.readCall != nil {
			return session.AssistantMessage{ToolCalls: []session.ToolRequest{*m.readCall}}, nil
		}
		return session.AssistantMessage{ToolCalls: []session.ToolRequest{{ID: "read-note", Name: "memory", Arguments: `{"action":"read","path":"people/reader.md"}`}}}, nil
	}
	return session.AssistantMessage{Content: "Done."}, nil
}
func recallRequestText(messages []agent.Message) string {
	raw, _ := json.Marshal(messages)
	return string(raw)
}
func TestRecallTurnCompactionAndRestartUseFilteredRequests(t *testing.T) {
	f, id, _ := presetFixture(t, agentpreset.Definition{ID: "recall"})
	model := &recallCheckingModel{}
	claims := &sessionformat.ProcessClaims{}
	f.Storage = recallDiskStorage{store: sessionformat.FileStore{Root: filepath.Join(t.TempDir(), "sessions"), ProjectCWD: id.Workspace, Claim: claims.Acquire}, id: id.SessionID}
	f.Model = model
	f.Memory = memory.NewFolder(t.TempDir())
	f.RecallPolicy = "grep"
	recalls := 0
	f.RecallTurn = func(_ context.Context, _ string, turn recall.Turn) recall.Turn {
		if !turn.Background {
			recalls++
		}
		return turn
	}
	saveNote(t, f.Memory, memory.Note{Path: "people/chosen.md", Type: "Person", Title: "Zebra", Body: "CHOSEN_TURN_FACT"})
	saveNote(t, f.Memory, memory.Note{Path: "people/reader.md", Type: "Person", Title: "Reader", Body: "READ_TURN_FACT"})
	saveNote(t, f.Memory, memory.Note{Path: memory.PreferencesPath, Body: "PREFERENCE_TO_DELETE"})
	live, err := f.Activate(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = live.Agent.RunTextTurn(t.Context(), "Zebra "+strings.Repeat("context for the ordinary conversation. ", 120)); err != nil {
		t.Fatal(err)
	}
	if recalls != 1 {
		t.Fatalf("two model steps recalled %d times", recalls)
	}
	if len(model.requests) != 2 || !strings.Contains(recallRequestText(model.requests[0]), "CHOSEN_TURN_FACT") || !strings.Contains(recallRequestText(model.requests[1]), "READ_TURN_FACT") {
		t.Fatalf("recall/read did not reach first turn: %+v", model.requests)
	}
	for i, msg := range model.requests[0] {
		if strings.Contains(msg.Content, "CHOSEN_TURN_FACT") {
			if i+1 >= len(model.requests[0]) || !strings.HasPrefix(model.requests[0][i+1].Content, "Zebra ") {
				t.Fatal("chosen note is not immediately before owner")
			}
		}
	}
	if _, err = live.Agent.RunTextTurn(t.Context(), "Continue."); err != nil {
		t.Fatal(err)
	}
	last := recallRequestText(model.requests[len(model.requests)-1])
	for _, gone := range []string{"CHOSEN_TURN_FACT", "READ_TURN_FACT"} {
		if strings.Contains(last, gone) {
			t.Fatalf("turn two leaked %s", gone)
		}
	}
	if !strings.Contains(last, "Memory read, removed after its turn") {
		t.Fatal("read result was dropped instead of redacted")
	}
	if _, err = f.Memory.Forget(t.Context(), memory.PreferencesPath, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = live.Agent.RunTextTurn(t.Context(), "Check the current preference."); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(recallRequestText(model.requests[len(model.requests)-1]), "PREFERENCE_TO_DELETE") {
		t.Fatal("deleted preference remains in request")
	}
	if compacted, err := live.Agent.CompactNow(t.Context()); err != nil || !compacted {
		t.Fatalf("compact: %v %v", compacted, err)
	}
	if len(model.summaries) == 0 {
		t.Fatal("summary was not exercised")
	}
	for _, req := range model.summaries {
		for _, gone := range []string{"CHOSEN_TURN_FACT", "READ_TURN_FACT", "PREFERENCE_TO_DELETE"} {
			if strings.Contains(recallRequestText(req), gone) {
				t.Fatalf("summary absorbed %s", gone)
			}
		}
	}
	if err = live.Close(); err != nil {
		t.Fatal(err)
	}
	resumed, err := f.Resume(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	if _, err = resumed.Agent.RunTextTurn(t.Context(), "Continue after restarting."); err != nil {
		t.Fatal(err)
	}
	last = recallRequestText(model.requests[len(model.requests)-1])
	for _, gone := range []string{"CHOSEN_TURN_FACT", "READ_TURN_FACT", "PREFERENCE_TO_DELETE"} {
		if strings.Contains(last, gone) {
			t.Fatalf("restart leaked %s", gone)
		}
	}
}

func TestRecallRunsOncePerOwnerMessageAndKeepsStableHead(t *testing.T) {
	f, id, m := presetFixture(t, agentpreset.Definition{ID: "stable-recall"})
	f.Memory = memory.NewFolder(t.TempDir())
	f.RecallPolicy = "folder"
	calls := 0
	f.RecallTurn = func(_ context.Context, _ string, turn recall.Turn) recall.Turn {
		if !turn.Background {
			calls++
		}
		return turn
	}
	live, err := f.Activate(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	for _, text := range []string{"hello", "continue"} {
		if _, err = live.Agent.RunTextTurn(t.Context(), text); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("recall ran %d times for two owner messages", calls)
	}
	first, last := m.messages[0], m.messages[len(m.messages)-1]
	if len(first) == 0 || len(last) == 0 || first[0].Role != "system" || recallRequestText(first[:1]) != recallRequestText(last[:1]) {
		t.Fatal("unchanged memory changed the cached system head")
	}
}

func TestNonePolicySuppliesOnlyCurrentChat(t *testing.T) {
	f, id, m := presetFixture(t, agentpreset.Definition{ID: "none-recall"})
	f.Memory = memory.NewFolder(t.TempDir())
	f.RecallPolicy = "none"
	saveNote(t, f.Memory, memory.Note{Path: memory.CorePath, Body: "PRIVATE_CORE_FACT"})
	live, err := f.Activate(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, err = live.Agent.RunTextTurn(t.Context(), "Hello"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(recallRequestText(m.messages[0]), "PRIVATE_CORE_FACT") || strings.Contains(recallRequestText(m.messages[0]), "persistent memory across sessions") {
		t.Fatal("none received memory")
	}
	for _, spec := range m.specs[0] {
		if spec.Name == "memory" || spec.Name == "session_search" {
			t.Fatalf("none advertised %s", spec.Name)
		}
	}
}

func TestJoiningOwnerMessageChoosesAgainBeforeNextStep(t *testing.T) {
	f, id, _ := presetFixture(t, agentpreset.Definition{ID: "joined-recall"})
	f.Memory = memory.NewFolder(t.TempDir())
	f.RecallPolicy = "grep"
	saveNote(t, f.Memory, memory.Note{Path: "people/zebra.md", Type: "Person", Title: "Zebra", Body: "FIRST_SELECTION"})
	saveNote(t, f.Memory, memory.Note{Path: "people/quokka.md", Type: "Person", Title: "Quokka", Body: "JOINED_SELECTION"})
	saveNote(t, f.Memory, memory.Note{Path: "people/reader.md", Type: "Person", Title: "Reader", Body: "READ_TURN_FACT"})
	model := &recallCheckingModel{}
	f.Model = model
	calls := 0
	f.RecallTurn = func(_ context.Context, _ string, turn recall.Turn) recall.Turn {
		if !turn.Background {
			calls++
		}
		return turn
	}
	live, err := f.Activate(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	model.onFirst = func(ctx context.Context) error {
		messageID, err := live.Agent.AcceptText(ctx, "Quokka")
		if err != nil {
			return err
		}
		return live.Agent.UpdateQueuedMessage(ctx, messageID, true)
	}
	if _, err = live.Agent.RunTextTurn(t.Context(), "Zebra"); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(model.requests) != 2 {
		t.Fatalf("joining recall: calls=%d requests=%d", calls, len(model.requests))
	}
	second := recallRequestText(model.requests[1])
	if !strings.Contains(second, "JOINED_SELECTION") || strings.Contains(second, "FIRST_SELECTION") {
		t.Fatalf("joining message reused old selection: %s", second)
	}
}

type recallDiskStorage struct {
	store sessionformat.FileStore
	id    string
}

func (s recallDiskStorage) CreateNative(ctx context.Context, header sessionformat.Header) (sessionformat.EventJournal, error) {
	return s.store.Create(ctx, header)
}
func (s recallDiskStorage) OpenNative(ctx context.Context) (sessionformat.EventJournal, sessionformat.PhysicalArtifact, error) {
	return s.store.Open(ctx, s.id)
}

func TestFilesystemMemoryReadsExpireAfterTheirTurn(t *testing.T) {
	for _, name := range []string{"readfile", "searchfiles", "listfiles"} {
		t.Run(name, func(t *testing.T) {
			f, id, _ := presetFixture(t, agentpreset.Definition{ID: "file-recall"})
			f.Memory = memory.NewFolder(t.TempDir())
			f.RecallPolicy = "folder"
			saveNote(t, f.Memory, memory.Note{Path: "people/onlyhere.md", Type: "Person", Title: "Only here", Body: "FILE_READ_FACT"})
			path := f.Memory.Root()
			if name == "readfile" {
				path = filepath.Join(path, "people", "onlyhere.md")
			} else if name == "listfiles" {
				path = filepath.Join(path, "people")
			}
			args := map[string]any{"path": path}
			if name == "searchfiles" {
				args["pattern"] = "FILE_READ" // The call itself stays in the chat.
			}
			raw, _ := json.Marshal(args)
			model := &recallCheckingModel{readCall: &session.ToolRequest{ID: "file-memory-read", Name: name, Arguments: string(raw)}}
			f.Model = model
			live, err := f.Activate(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			defer live.Close()
			if _, err = live.Agent.RunTextTurn(t.Context(), "Read the note."); err != nil {
				t.Fatal(err)
			}
			first := recallRequestText(model.requests[len(model.requests)-1])
			if !strings.Contains(first, "onlyhere.md") {
				t.Fatalf("real file tool did not read the note: %s", first)
			}
			if _, err = live.Agent.RunTextTurn(t.Context(), "Continue."); err != nil {
				t.Fatal(err)
			}
			last := recallRequestText(model.requests[len(model.requests)-1])
			if strings.Contains(last, "FILE_READ_FACT") || !strings.Contains(last, "Memory read, removed after its turn") {
				t.Fatalf("filesystem memory result retained: %s", last)
			}
		})
	}
}

func TestChosenRecallRespectsUserMemoryPreset(t *testing.T) {
	for _, policy := range []string{"full", "grep", "walls", "scout"} {
		t.Run(policy, func(t *testing.T) {
			f, id, m := presetFixture(t, agentpreset.Definition{ID: "notes-only-recall", RuntimeSources: agentpreset.Selection{DenyNames: []string{"memory:user"}}})
			f.Memory = memory.NewFolder(t.TempDir())
			f.RecallPolicy = policy
			f.Model = presetModelFunc(func(ctx context.Context, messages []agent.Message, specs []agent.ToolSpec) (session.AssistantMessage, error) {
				response, err := m.Complete(ctx, messages, specs)
				if agent.ModelCallOptionsFromContext(ctx).Purpose == "recall" {
					response.Content = `{"notes":[{"path":"me/private.md","mode":"silent"},{"path":"topics/work/project.md","mode":"silent"}]}`
				}
				return response, err
			})
			f.RecallTurn = func(_ context.Context, _ string, turn recall.Turn) recall.Turn { turn.Topic = "work"; return turn }
			saveNote(t, f.Memory, memory.Note{Path: "me/private.md", Type: "Note", Title: "Zebra", Body: "DENIED_USER_FACT"})
			saveNote(t, f.Memory, memory.Note{Path: "topics/work/project.md", Type: "Note", Title: "Zebra", Body: "ALLOWED_PROJECT_FACT"})
			live, err := f.Activate(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			defer live.Close()
			if _, err = live.Agent.RunTextTurn(t.Context(), "Zebra"); err != nil {
				t.Fatal(err)
			}
			for _, request := range m.messages {
				if strings.Contains(recallRequestText(request), "DENIED_USER_FACT") {
					t.Fatal("denied me/ note reached a model request")
				}
			}
			if !strings.Contains(recallRequestText(m.messages[len(m.messages)-1]), "ALLOWED_PROJECT_FACT") {
				t.Fatal("allowed project note was lost")
			}
		})
	}
}

func TestFullRecallRespectsIndependentMemoryPermissions(t *testing.T) {
	include := false
	for _, test := range []struct {
		name        string
		definition  agentpreset.Definition
		user, notes bool
	}{
		{"default", agentpreset.Definition{}, true, true},
		{"user-only", agentpreset.Definition{RuntimeSources: agentpreset.Selection{DenyNames: []string{"memory:notes"}}}, true, false},
		{"notes-only", agentpreset.Definition{RuntimeSources: agentpreset.Selection{DenyNames: []string{"memory:user"}}}, false, true},
		{"neither", agentpreset.Definition{RuntimeSources: agentpreset.Selection{DenyNames: []string{"memory:user", "memory:notes"}}}, false, false},
		{"no-memory-source", agentpreset.Definition{RuntimeSources: agentpreset.Selection{DenySources: []agentpreset.SourceRef{"builtin:memory"}}}, false, false},
		{"no-runtime", agentpreset.Definition{Persona: agentpreset.PersonaSpec{IncludeRuntimeContext: &include}}, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := test.definition
			d.ID = "full-recall-permissions"
			f, id, m := presetFixture(t, d)
			f.Memory = memory.NewFolder(t.TempDir())
			f.RecallPolicy = "full"
			// These are chosen notes, not the always-loaded core or preferences.
			saveNote(t, f.Memory, memory.Note{Path: "me/private.md", Type: "Note", Title: "Private", Body: "CHOSEN_USER_FACT"})
			saveNote(t, f.Memory, memory.Note{Path: "topics/work/project.md", Type: "Note", Title: "Project", Body: "CHOSEN_PROJECT_FACT"})
			live, err := f.Activate(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			defer live.Close()
			if _, err = live.Agent.RunTextTurn(t.Context(), "Use the permitted notes."); err != nil {
				t.Fatal(err)
			}
			if len(m.messages) == 0 {
				t.Fatal("no model request captured")
			}
			for _, request := range m.messages {
				text := recallRequestText(request)
				if strings.Contains(text, "CHOSEN_USER_FACT") != test.user || strings.Contains(text, "CHOSEN_PROJECT_FACT") != test.notes {
					t.Fatalf("wrong chosen memory for %s: %s", test.name, text)
				}
			}
		})
	}
}

func TestTurnWithoutChosenNotesHasNoEmptyMessage(t *testing.T) {
	f, id, m := presetFixture(t, agentpreset.Definition{ID: "empty-recall"})
	f.Memory = memory.NewFolder(t.TempDir())
	live, err := f.Activate(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, err = live.Agent.RunTextTurn(t.Context(), "Hello"); err != nil {
		t.Fatal(err)
	}
	for _, message := range m.messages[0] {
		if message.Role == "user" && strings.TrimSpace(message.Content) == "" {
			t.Fatalf("a provider refuses an empty message: %s", recallRequestText(m.messages[0]))
		}
	}
}

// Background news that joins a turn is not a new subject: the answer still needs its notes.
func TestBackgroundNewsKeepsTheNotesOfTheRunningTurn(t *testing.T) {
	f, id, _ := presetFixture(t, agentpreset.Definition{ID: "news-recall"})
	f.Memory = memory.NewFolder(t.TempDir())
	f.RecallPolicy = "grep"
	saveNote(t, f.Memory, memory.Note{Path: "people/zebra.md", Type: "Person", Title: "Zebra", Body: "OWNER_SELECTION"})
	saveNote(t, f.Memory, memory.Note{Path: "people/reader.md", Type: "Person", Title: "Reader", Body: "READ_TURN_FACT"})
	model := &recallCheckingModel{}
	f.Model = model
	live, err := f.Activate(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	news := func(ctx context.Context, id string, send func(context.Context, json.RawMessage) (string, error)) error {
		raw, _ := json.Marshal(map[string]any{"id": id, "role": "user", "source": map[string]any{"kind": "subagent-settled", "form": "notice", "summary": "done", "senderSessionId": "child"},
			"content": []any{map[string]any{"type": "text", "text": "A helper finished."}}})
		_, err := send(ctx, raw)
		return err
	}
	model.onFirst = func(ctx context.Context) error {
		return news(ctx, "news-1", live.Agent.SteerMessage)
	}
	if _, err = live.Agent.RunTextTurn(t.Context(), "Zebra"); err != nil {
		t.Fatal(err)
	}
	second := recallRequestText(model.requests[1])
	for _, want := range []string{"OWNER_SELECTION", "READ_TURN_FACT", "A helper finished."} {
		if !strings.Contains(second, want) {
			t.Fatalf("the running turn lost %s: %s", want, second)
		}
	}
	// A turn that such news starts is another one.
	if err = news(t.Context(), "news-2", live.Agent.AcceptMessage); err != nil {
		t.Fatal(err)
	}
	if _, _, err = live.Agent.RunNext(t.Context()); err != nil {
		t.Fatal(err)
	}
	last := recallRequestText(model.requests[len(model.requests)-1])
	if strings.Contains(last, "OWNER_SELECTION") || strings.Contains(last, "READ_TURN_FACT") {
		t.Fatalf("notes of the turn before stayed: %s", last)
	}
}

func TestUnreadableMemoryDoesNotStopTheAnswer(t *testing.T) {
	f, id, m := presetFixture(t, agentpreset.Definition{ID: "broken-recall"})
	root := filepath.Join(t.TempDir(), "memory")
	if err := os.WriteFile(root, []byte("not a folder"), 0600); err != nil {
		t.Fatal(err)
	}
	f.Memory = memory.NewFolder(root)
	live, err := f.Activate(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, err = live.Agent.RunTextTurn(t.Context(), "Hello"); err != nil || len(m.messages) == 0 {
		t.Fatalf("the owner got no answer: %v", err)
	}
}

func TestRecallGoalsRespectRuntimeGrants(t *testing.T) {
	for _, policy := range []string{"full", "scout", "folder", "grep"} {
		for _, scope := range []struct {
			name      string
			selection agentpreset.Selection
			allowed   bool
		}{
			{name: "default", allowed: true},
			{name: "goals-denied", selection: agentpreset.Selection{DenyNames: []string{"goals"}}},
			{name: "board-denied", selection: agentpreset.Selection{DenySources: []agentpreset.SourceRef{"builtin:board"}}},
			{name: "goals-only", selection: agentpreset.Selection{AllowNames: &[]string{"goals"}}, allowed: true},
			{name: "board-only", selection: agentpreset.Selection{AllowSources: &[]agentpreset.SourceRef{"builtin:board"}}, allowed: true},
			{name: "memory-denied", selection: agentpreset.Selection{DenySources: []agentpreset.SourceRef{"builtin:memory"}}, allowed: true},
			{name: "goals-allowed", selection: agentpreset.Selection{AllowNames: &[]string{"goals", "memory:user", "memory:notes"}}, allowed: true},
			{name: "board-allowed", selection: agentpreset.Selection{AllowSources: &[]agentpreset.SourceRef{"builtin:board", "builtin:memory"}}, allowed: true},
		} {
			t.Run(policy+"/"+scope.name, func(t *testing.T) {
				f, id, m := presetFixture(t, agentpreset.Definition{ID: "goal-grants", RuntimeSources: scope.selection})
				f.Memory = memory.NewFolder(t.TempDir())
				f.RecallPolicy = policy
				saveNote(t, f.Memory, memory.Note{Path: memory.CorePath, Body: "USER_MEMORY_FACT"})
				saveNote(t, f.Memory, memory.Note{Path: "topics/work/topic.md", Type: "Topic", Title: "Work", Body: "TOPIC_MEMORY_FACT"})
				f.RecallTurn = func(_ context.Context, _ string, turn recall.Turn) recall.Turn {
					turn.Topic = "work"
					turn.Goals = []recall.Goal{
						{Path: "goal:work", Topic: "work", Text: "LOCAL_GOAL_FACT"},
						{Path: "goal:travel", Topic: "travel", Text: "Zebra OTHER_GOAL_FACT"},
					}
					return turn
				}
				scoutCalls := 0
				f.Model = presetModelFunc(func(ctx context.Context, messages []agent.Message, specs []agent.ToolSpec) (session.AssistantMessage, error) {
					if agent.ModelCallOptionsFromContext(ctx).Purpose == "recall" {
						scoutCalls++
						text := recallRequestText(messages)
						for _, fact := range []string{"LOCAL_GOAL_FACT", "OTHER_GOAL_FACT"} {
							if strings.Contains(text, fact) != scope.allowed {
								t.Fatalf("wrong goal permission in scout input for %s: %s", fact, text)
							}
						}
						return session.AssistantMessage{Content: `{"notes":[{"path":"goal:travel","mode":"mention"}],"dates":[]}`}, nil
					}
					return m.Complete(ctx, messages, specs)
				})
				live, err := f.Activate(t.Context(), id)
				if err != nil {
					t.Fatal(err)
				}
				defer live.Close()
				if _, err = live.Agent.RunTextTurn(t.Context(), "Zebra"); err != nil {
					t.Fatal(err)
				}
				// Exercise the same downstream section filter as native_runtime.go.
				f.Preset = live.Preset
				rows, err := f.memoryRecallContext(t.Context(), live.Agent, id.SessionID)
				if err != nil {
					t.Fatal(err)
				}
				for _, row := range rows {
					if strings.Contains(row.Text, "LOCAL_GOAL_FACT") && (row.Name != "goals" || row.Source != "builtin:board") {
						t.Fatalf("goal lost its board source: %+v", row)
					}
				}
				filtered := filterPresetContexts(f.Preset, rows, true)
				localGoal := false
				for _, row := range filtered {
					localGoal = localGoal || strings.Contains(row.Text, "LOCAL_GOAL_FACT")
				}
				if localGoal != scope.allowed {
					t.Fatalf("downstream filter changed goal permission: %+v", filtered)
				}
				if policy == "scout" && scoutCalls == 0 {
					t.Fatal("scout input was not exercised")
				}
				if len(m.messages) == 0 {
					t.Fatal("no answer request captured")
				}
				for _, request := range m.messages {
					text := recallRequestText(request)
					for _, note := range []struct{ name, fact string }{{"memory:user", "USER_MEMORY_FACT"}, {"memory:notes", "TOPIC_MEMORY_FACT"}} {
						if strings.Contains(text, note.fact) != scope.selection.Allows(note.name, "builtin:memory") {
							t.Fatalf("wrong memory permission for %s: %s", note.name, text)
						}
					}
					if strings.Contains(text, "LOCAL_GOAL_FACT") != scope.allowed {
						t.Fatalf("wrong goal permission in topic context: %s", text)
					}
					if strings.Contains(text, "OTHER_GOAL_FACT") != (scope.allowed && policy != "folder") {
						t.Fatalf("wrong goal permission in chosen context: %s", text)
					}
				}
			})
		}
	}
}
