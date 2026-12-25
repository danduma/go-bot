package assembly

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/memory"
	"kami/harness/recall"
)

func TestMemoryRuntimeContextFollowsPresetIndependentlyOfToolAndSystem(t *testing.T) {
	include := false
	for _, test := range []struct {
		name                        string
		definition                  agentpreset.Definition
		user, notes, tool, guidance bool
	}{
		{"default", agentpreset.Definition{}, true, true, true, true},
		{"user-only", agentpreset.Definition{RuntimeSources: agentpreset.Selection{DenyNames: []string{"memory:notes"}}}, true, false, true, true},
		{"notes-only", agentpreset.Definition{RuntimeSources: agentpreset.Selection{DenyNames: []string{"memory:user"}}}, false, true, true, true},
		{"no-memory-context", agentpreset.Definition{RuntimeSources: agentpreset.Selection{DenySources: []agentpreset.SourceRef{"builtin:memory"}}}, false, false, true, true},
		{"no-memory-tool", agentpreset.Definition{Tools: agentpreset.Selection{DenyNames: []string{"memory"}}}, true, true, false, true},
		{"no-memory-guidance", agentpreset.Definition{PromptSections: agentpreset.Selection{DenyNames: []string{"memory:instruction"}}}, true, true, true, false},
		{"no-runtime", agentpreset.Definition{Persona: agentpreset.PersonaSpec{IncludeRuntimeContext: &include}}, false, false, true, true},
		{"complete-system", agentpreset.Definition{Persona: agentpreset.PersonaSpec{Prefix: "Only this identity.", Complete: true}}, true, true, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := test.definition
			d.ID = "memory-policy"
			f, id, m := presetFixture(t, d)
			f.Memory = memory.NewFolder(t.TempDir())
			f.RecallTurn = func(_ context.Context, _ string, turn recall.Turn) recall.Turn { turn.Topic = "work"; return turn }
			saveNote(t, f.Memory, memory.Note{Path: memory.CorePath, Body: "USER_SAVED_FACT"})
			saveNote(t, f.Memory, memory.Note{Path: "topics/work/topic.md", Type: "Topic", Title: "Work", Body: "AGENT_SAVED_NOTE"})
			live, err := f.Activate(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			defer live.Close()
			if _, err := live.Agent.RunTextTurn(t.Context(), "Check the current background context."); err != nil {
				t.Fatal(err)
			}
			request := m.messages[len(m.messages)-1]
			runtime := memoryRuntimeText(request)
			if strings.Contains(runtime, "USER_SAVED_FACT") != test.user || strings.Contains(runtime, "AGENT_SAVED_NOTE") != test.notes {
				t.Fatalf("wrong memory context for %s: %s", test.name, runtime)
			}
			for _, text := range []string{"USER_SAVED_FACT", "AGENT_SAVED_NOTE"} {
				if memorySystemContains(request, text) {
					t.Fatal("saved content leaked into system", text)
				}
			}
			if memorySystemContains(request, "You have persistent memory across sessions") != test.guidance {
				t.Fatal("fixed guidance did not follow PromptSections")
			}
			tool := slices.ContainsFunc(m.specs[len(m.specs)-1], func(spec agent.ToolSpec) bool { return spec.Name == "memory" })
			if tool != test.tool {
				t.Fatal("memory context policy changed tool availability")
			}
			for _, e := range live.Session.DurableEvents() {
				var snapshot struct {
					Source struct {
						Kind     string
						Sections []agent.RuntimeContextSection
					}
				}
				if e.Type != "user/message" || json.Unmarshal(e.Data, &snapshot) != nil || snapshot.Source.Kind != "runtime-context" {
					continue
				}
				for _, section := range snapshot.Source.Sections {
					if strings.HasPrefix(section.Name, "memory:") && section.Source != "builtin:memory" {
						t.Fatal("memory lost its contribution source")
					}
				}
			}
		})
	}
}

func TestInvalidMemoryContextKeepsValidNotesAndDoesNotRewriteFiles(t *testing.T) {
	f, id, m := presetFixture(t, agentpreset.Definition{ID: "partial-memory"})
	dir := t.TempDir()
	f.Memory = memory.NewFolder(dir)
	f.RecallTurn = func(_ context.Context, _ string, turn recall.Turn) recall.Turn { turn.Topic = "work"; return turn }
	saveNote(t, f.Memory, memory.Note{Path: "topics/work/topic.md", Type: "Topic", Title: "Work", Body: "VALID_NOTE"})
	path := filepath.Join(dir, "me", "core.md")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	invalid := []byte{0xff, 0xfe}
	if err := os.WriteFile(path, invalid, 0600); err != nil {
		t.Fatal(err)
	}
	live, err := f.Activate(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, err := live.Agent.RunTextTurn(t.Context(), "Use any valid saved context."); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(memoryRuntimeText(m.messages[0]), "VALID_NOTE") {
		t.Fatal("invalid user memory hid valid Agent notes")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, invalid) {
		t.Fatal("invalid memory file was changed", err)
	}
}

func TestResumeReplacesLegacyMemorySystemWithCurrentRuntimeSnapshot(t *testing.T) {
	f, id, m := presetFixture(t, agentpreset.Definition{ID: "legacy-memory"})
	f.SystemPrompt = "Legacy system with OLD_MEMORY_ENTRY"
	live, err := f.Activate(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.Agent.RunTextTurn(t.Context(), "Earlier request."); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	f.SystemPrompt = "Current system rules."
	f.Memory = memory.NewFolder(t.TempDir())
	saveNote(t, f.Memory, memory.Note{Path: memory.CorePath, Body: "CURRENT_MEMORY_ENTRY"})
	resumed, err := f.Resume(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	if _, err := resumed.Agent.RunTextTurn(t.Context(), "Continue with current memory."); err != nil {
		t.Fatal(err)
	}
	request := m.messages[len(m.messages)-1]
	if memorySystemContains(request, "OLD_MEMORY_ENTRY") || memorySystemContains(request, "CURRENT_MEMORY_ENTRY") || !strings.Contains(memoryRuntimeText(request), "CURRENT_MEMORY_ENTRY") {
		t.Fatal("legacy memory remained active in system")
	}
	legacyRetained := false
	for _, e := range resumed.Session.DurableEvents() {
		legacyRetained = legacyRetained || (e.Type == "system/message" && bytes.Contains(e.Data, []byte("OLD_MEMORY_ENTRY")))
	}
	if !legacyRetained {
		t.Fatal("migration rewrote the historical log")
	}
}
