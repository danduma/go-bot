package host

import (
	"context"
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
)

type spacePresetModelFunc func(context.Context, []agent.Message, []agent.ToolSpec) (modeldata.AssistantMessage, error)

func (f spacePresetModelFunc) Complete(ctx context.Context, messages []agent.Message, specs []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	return f(ctx, messages, specs)
}

func TestStandardOwnsSpaceSkillsAndTool(t *testing.T) {
	for _, preset := range []string{agentpreset.Standard} {
		t.Run(preset, func(t *testing.T) {
			root := t.TempDir()
			home := filepath.Join(root, ".dsh")
			cwd := filepath.Join(root, "workspace")
			if err := os.MkdirAll(cwd, 0700); err != nil {
				t.Fatal(err)
			}
			if err := seedSkillCreator(home, ""); err != nil {
				t.Fatal(err)
			}
			if err := seedSpaceBuilder(home, ""); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"agent-browser", "general-ui-guidance", "calendar-connector"} {
				path := filepath.Join(home, "skills", name)
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: Shared capability\n---\nSHARED-"+name), 0600); err != nil {
					t.Fatal(err)
				}
			}
			step := 0
			catalogSeen := false
			sequence := []string{"space-builder", "agent-browser", "general-ui-guidance", "calendar-connector", "skill-creator"}
			model := spacePresetModelFunc(func(_ context.Context, messages []agent.Message, specs []agent.ToolSpec) (modeldata.AssistantMessage, error) {
				hasSpace, hasDelegate := false, false
				for _, spec := range specs {
					if spec.Name == "space" {
						hasSpace = true
					}
					if spec.Name == "space_agent" {
						hasDelegate = true
					}
				}
				if !hasSpace {
					t.Errorf("raw Space tool exposed for %s: %t", preset, hasSpace)
				}
				if hasDelegate {
					t.Errorf("delegation tool exposed for %s: %t", preset, hasDelegate)
				}
				for _, m := range messages {
					if strings.Contains(m.Content, "<available_skills>") {
						catalogSeen = true
						for _, name := range sequence {
							visible := strings.Contains(m.Content, "- `"+name+"`:")
							want := true
							if visible != want {
								t.Errorf("catalog visibility %s=%t for %s", name, visible, preset)
							}
						}
					}
				}
				if step > 0 {
					name := sequence[step-1]
					found := false
					for _, m := range messages {
						if m.Role == "tool" && m.ToolCallID == name {
							found = true
							denied := false
							if m.IsError != denied {
								t.Errorf("skill %s denied=%t, expected %t: %s", name, m.IsError, denied, m.Content)
							}
						}
					}
					if !found {
						t.Errorf("no actual skill result for %s", name)
					}
				}
				if step == len(sequence) {
					return modeldata.AssistantMessage{Content: "Checked the effective capabilities."}, nil
				}
				name := sequence[step]
				step++
				return modeldata.AssistantMessage{ToolCalls: []modeldata.ToolRequest{{ID: name, Name: "skill", Arguments: `{"name":"` + name + `"}`}}}, nil
			})
			id := "preset-" + preset
			claims := &sessionformat.ProcessClaims{}
			factory := assembly.NativeFactory{Presets: newHostPresetRegistry(), PresetToolProviders: map[string]assembly.NativePresetToolProvider{"space": newSpaceToolProvider(nil)}, Storage: executor.NativeFileStorage{Store: sessionformat.FileStore{Root: filepath.Join(root, "journals"), ProjectCWD: cwd, Claim: claims.Acquire}, SessionID: id}, Builder: backgroundTestBuilder{root: root}, Model: model, Provider: "test", ModelID: "test-model", SystemPrompt: assembly.DefaultCoreSystemPrompt, Limits: agent.Limits{MaxSteps: 8, MaxToolCalls: 8, MaxModelCalls: 8}}
			live, err := factory.Activate(t.Context(), assembly.NativeRuntimeIdentity{UserID: "test", SessionID: id, Workspace: cwd, AgentPreset: preset})
			if err != nil {
				t.Fatal(err)
			}
			defer live.Close()
			if _, err := live.Agent.RunTextTurn(t.Context(), "Check skills available to this role."); err != nil {
				t.Fatal(err)
			}
			if !catalogSeen {
				t.Fatal("no effective Skill catalog was checked")
			}
		})
	}
}
