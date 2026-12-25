package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/assembly"
	sessionformat "kami/harness/session"
	"kami/internal/apps"
	"kami/internal/executor"
	"kami/internal/modeldata"
)

func TestAppReadsUseCommonThresholdAndRetainCompleteJSON(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "workspace")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := apps.Open(filepath.Join(root, "apps.sqlite"), filepath.Join(filepath.Dir(filepath.Join(root, "apps.sqlite")), "projects"))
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
		var batch []apps.RecordMutation
		if id == small.ID {
			batch = []apps.RecordMutation{{ChangeID: "small", Operation: "put", Collection: "notes", ID: "small", Value: raw}}
		} else {
			for i, note := range notes {
				value, _ := json.Marshal(note)
				batch = append(batch, apps.RecordMutation{ChangeID: fmt.Sprint(i), Operation: "put", Collection: "notes", ID: fmt.Sprint(i), Value: value})
			}
		}
		if _, err = store.WriteRecords(t.Context(), id, batch); err != nil {
			t.Fatal(err)
		}
	}
	step := 0
	model := appPresetModelFunc(func(_ context.Context, messages []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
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
				var data apps.RecordQueryResult
				if err = json.Unmarshal([]byte(toolMessage.Content), &data); err != nil || len(data.Rows) != 1 || data.Rows[0][0] != string(smallJSON) {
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
				var data apps.RecordQueryResult
				if e = json.Unmarshal(full, &data); e != nil || len(data.Rows) != 900 || !strings.Contains(data.Rows[899][0].(string), "A complete note.") {
					t.Fatal("generic file lost the complete JSON result", e)
				}

				return modeldata.AssistantMessage{Content: "Complete data remains accessible."}, nil
			}
		}
		id := small.ID
		if step == 1 {
			id = large.ID
		}
		args, _ := json.Marshal(map[string]string{"operation": "query", "id": id, "query": "SELECT value FROM records WHERE deleted=0 ORDER BY position"})
		callID := "read-" + string(rune('0'+step))
		step++
		return modeldata.AssistantMessage{ToolCalls: []modeldata.ToolRequest{{ID: callID, Name: "app", Arguments: string(args)}}}, nil
	})
	claims := &sessionformat.ProcessClaims{}
	factory := assembly.NativeFactory{Presets: newHostPresetRegistry(), PresetToolProviders: map[string]assembly.NativePresetToolProvider{"app": newAppToolProvider(store)}, Storage: executor.NativeFileStorage{Store: sessionformat.FileStore{Root: filepath.Join(root, "journals"), ProjectCWD: cwd, Claim: claims.Acquire}, SessionID: "reader"}, Builder: backgroundTestBuilder{root: root}, Model: model, Provider: "test", ModelID: "test", SystemPrompt: assembly.DefaultCoreSystemPrompt, Limits: agent.Limits{MaxSteps: 4, MaxToolCalls: 4, MaxModelCalls: 4}}
	live, err := factory.Activate(t.Context(), assembly.NativeRuntimeIdentity{UserID: "test", SessionID: "reader", Workspace: cwd, AgentPreset: agentpreset.Standard})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, err = live.Agent.RunTextTurn(t.Context(), "Read small and large App JSON."); err != nil {
		t.Fatal(err)
	}
}
