package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/assembly"
	sessionformat "kami/harness/session"
	"kami/internal/executor"
	"kami/internal/modeldata"
	"kami/internal/spaces"
)

func TestSpaceReadsUseCommonThresholdAndRetainCompleteJSON(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "workspace")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := spaces.Open(filepath.Join(root, "spaces.sqlite"), filepath.Join(filepath.Dir(filepath.Join(root, "spaces.sqlite")), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	small, _ := store.Create(t.Context(), "Small", "")
	large, _ := store.Create(t.Context(), "Large", "")
	smallJSON, _ := json.Marshal(map[string]any{"notes": []any{map[string]string{"text": strings.Repeat("s", 32<<10)}}})
	notes := make([]map[string]string, 900)
	for i := range notes {
		notes[i] = map[string]string{"text": strings.Repeat("A complete note. ", 100)}
	}
	largeJSON, _ := json.Marshal(map[string]any{"notes": notes, "preferences": map[string]any{"theme": "paper"}})
	for id, raw := range map[string]json.RawMessage{small.ID: smallJSON, large.ID: largeJSON} {
		if _, err = store.WriteData(t.Context(), id, spaces.Data{Value: raw}); err != nil {
			t.Fatal(err)
		}
	}
	step := 0
	model := spacePresetModelFunc(func(_ context.Context, messages []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
		if step > 0 {
			var toolMessage *agent.Message
			for i := range messages {
				if messages[i].Role == "tool" && messages[i].ToolCallID == "read-"+string(rune('0'+step-1)) {
					toolMessage = &messages[i]
				}
			}
			if toolMessage == nil || toolMessage.IsError {
				t.Fatalf("missing successful data read: %+v", toolMessage)
			}
			if step == 1 {
				var data spaces.Data
				if err = json.Unmarshal([]byte(toolMessage.Content), &data); err != nil || string(data.Value) != string(smallJSON) {
					t.Fatal("small JSON not inline", toolMessage.Content, err)
				}
				files, _ := filepath.Glob(filepath.Join(cwd, ".agent/tool-spill/*"))
				if len(files) != 0 {
					t.Fatal("small read created a file")
				}
			} else {
				if !strings.Contains(toolMessage.Content, "Full formatted result stored at:") {
					t.Fatal("generic retention notice absent", toolMessage.Content)
				}
				files, _ := filepath.Glob(filepath.Join(cwd, ".agent/tool-spill/*"))
				if len(files) != 1 || !strings.HasSuffix(files[0], ".txt") || !strings.Contains(toolMessage.Content, files[0]) {
					t.Fatal("generic full-result file is not discoverable", files)
				}
				full, e := os.ReadFile(files[0])
				if e != nil {
					t.Fatal(e)
				}
				var data spaces.Data
				if e = json.Unmarshal(full, &data); e != nil || string(data.Value) != string(largeJSON) {
					t.Fatal("generic file lost the complete JSON result", e)
				}

				return modeldata.AssistantMessage{Content: "Complete data remains accessible."}, nil
			}
		}
		id := small.ID
		if step == 1 {
			id = large.ID
		}
		args, _ := json.Marshal(map[string]string{"operation": "read_data", "id": id})
		callID := "read-" + string(rune('0'+step))
		step++
		return modeldata.AssistantMessage{ToolCalls: []modeldata.ToolRequest{{ID: callID, Name: "space", Arguments: string(args)}}}, nil
	})
	claims := &sessionformat.ProcessClaims{}
	factory := assembly.NativeFactory{Presets: newHostPresetRegistry(), PresetToolProviders: map[string]assembly.NativePresetToolProvider{"space": newSpaceToolProvider(store)}, Storage: executor.NativeFileStorage{Store: sessionformat.FileStore{Root: filepath.Join(root, "journals"), ProjectCWD: cwd, Claim: claims.Acquire}, SessionID: "reader"}, Builder: backgroundTestBuilder{root: root}, Model: model, Provider: "test", ModelID: "test", SystemPrompt: assembly.DefaultCoreSystemPrompt, Limits: agent.Limits{MaxSteps: 4, MaxToolCalls: 4, MaxModelCalls: 4}}
	live, err := factory.Activate(t.Context(), assembly.NativeRuntimeIdentity{UserID: "test", SessionID: "reader", Workspace: cwd, AgentPreset: agentpreset.Standard})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, err = live.Agent.RunTextTurn(t.Context(), "Read small and large Space JSON."); err != nil {
		t.Fatal(err)
	}
}
