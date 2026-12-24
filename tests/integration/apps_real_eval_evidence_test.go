package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

func TestAppEvalEvidenceDistinguishesCatalogAndSuccessfulReads(t *testing.T) {
	for _, mode := range []string{"success", "catalog-only", "failed-skill", "failed-reference", "late-reference", "failed-image", "failed-preview"} {
		t.Run(mode, func(t *testing.T) {
			var journal bytes.Buffer
			var seq uint64
			emit := func(kind string, data any) {
				seq++
				b, err := json.Marshal(map[string]any{"type": kind, "seq": seq, "data": data})
				if err != nil {
					t.Fatal(err)
				}
				journal.Write(b)
				journal.WriteByte('\n')
			}
			tool := func(name string, args any, text string, failed bool) {
				callID := fmt.Sprintf("call-%d", seq)
				b, _ := json.Marshal(args)
				emit("tool/call", map[string]any{"name": name, "callId": callID, "arguments": string(b)})
				emit("tool/result", map[string]any{"message": map[string]any{"toolCallId": callID, "isError": failed, "content": []any{map[string]string{"type": "text", "text": text}}}})
			}
			emit("user/message", map[string]any{"content": "available_skills: app-builder agent-browser"})
			for _, name := range []string{"app-builder", "agent-browser"} {
				if mode == "catalog-only" && name == "app-builder" {
					continue
				}
				tool("skill", map[string]string{"name": name}, `<skill_content name="`+name+`">body</skill_content>`, mode == "failed-skill" && name == "app-builder")
			}
			paths := []string{"app-builder/references/platform.md", "awesome-design-md/design-md/notion/DESIGN.md"}
			for i, p := range paths {
				if mode == "late-reference" && i == len(paths)-1 {
					tool("app", map[string]string{"operation": "publish"}, "ready", false)
				}
				tool("readfile", map[string]string{"path": "/root/harness/.dsh/skills/" + p}, "<content>actual reference</content>", mode == "failed-reference" && i == 0)
			}
			tool("app", map[string]string{"operation": "publish"}, "ready", false)
			tool("shellexecute", map[string]string{"command": "agent-browser open http://localhost:5173"}, "browser checked", mode == "failed-preview")
			tool("readimage", map[string]string{"path": "/workspace/phone.png"}, "synthetic image result", mode == "failed-image")
			evidence, err := collectAppSkillEvidence(journal.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			loaded := evidence.LoadedSkills["app-builder"] != 0
			if loaded != (mode != "catalog-only" && mode != "failed-skill") {
				t.Fatalf("catalog entry or failed load counted as loaded: %+v", evidence)
			}
			if (evidence.ReadFiles["/root/harness/.dsh/skills/"+paths[0]] != 0) != (mode != "failed-reference") {
				t.Fatal("failed reference counted as read")
			}
			if (evidence.CheckedTools["readimage"] != 0) != (mode != "failed-image") ||
				(evidence.CheckedTools["shellexecute"] != 0) != (mode != "failed-preview") {
				t.Fatal("failed visual tool result counted as successful")
			}
			// Record the order without imposing a design-reference read order.
			if mode == "late-reference" && evidence.ReadFiles["/root/harness/.dsh/skills/"+paths[1]] <= evidence.FirstBuild {
				t.Fatal("actual late reference order was lost")
			}
		})
	}
}
