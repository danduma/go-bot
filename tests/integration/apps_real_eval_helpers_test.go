package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
)

type realAppEvalSpec struct {
	Kind     string          `json:"kind"`
	Title    string          `json:"title"`
	Prompt   string          `json:"prompt"`
	Records  json.RawMessage `json:"records"`
	Natural  bool            `json:"natural"`
	Fresh    bool            `json:"fresh"`
	Language string          `json:"language"`
}

func realAppTurnFailure(journal []byte) error {
	for _, line := range bytes.Split(journal, []byte("\n")) {
		var event struct {
			Type string
			Data struct {
				Reason struct {
					Kind  string
					Error struct{ Code, Message string }
				}
			}
		}
		if json.Unmarshal(line, &event) == nil && event.Type == "turn/end" && event.Data.Reason.Kind == "error" {
			return fmt.Errorf("turn failed: %s %s", event.Data.Reason.Error.Code, event.Data.Reason.Error.Message)
		}
	}
	return nil
}

func realAppTurnEnded(journal []byte) bool {
	ended := false
	for _, line := range bytes.Split(journal, []byte("\n")) {
		var event struct{ Type string }
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		if event.Type == "turn/start" {
			ended = false
		}
		if event.Type == "turn/end" {
			ended = true
		}
	}
	return ended
}

func (s realAppEvalSpec) validate() error {
	switch s.Kind {
	case "expenses", "travel", "reading", "planner":
	default:
		return fmt.Errorf("unsupported App evaluation kind %q", s.Kind)
	}
	if s.Title == "" || s.Prompt == "" || !json.Valid(s.Records) {
		return errors.New("App evaluation needs a title, prompt and valid seed records")
	}
	return nil
}

func realAppEvalPrompt(s realAppEvalSpec, id string) string {
	if s.Natural {
		return s.Prompt
	}
	interaction := "检查搜索、无结果和新增/编辑表单"
	if s.Kind == "travel" {
		interaction += "、按天切换与长备注"
	} else if s.Kind == "planner" {
		interaction += "、按天切换与完成/撤回"
	} else if s.Kind == "expenses" {
		interaction += "、分类筛选与金额校验"
	} else {
		interaction += "、标签筛选与摘要展开"
	}
	prompt := "请在当前会话中直接完成下面的应用任务，使用 app 工具构建、验证并发布。\nApp ID: " + id + "\n" + s.Prompt +
		"\n按手机体验设计一份统一 React TSX 前端，Web/桌面自然展示同一份界面。加载 app-builder 和平台说明。根据任务自行检查应用；需要时使用已安装的 agent-browser 打开项目的本地开发或静态服务器，设置 390×844 CSS 像素视口，" + interaction +
		"，保存 phone.png 与 editor.png。使用 readimage 读取实际截图判断布局，必要时调整。不要用截图像素数组或 OCR 替代看图。项目预览没有平台 SDK 时不要把数据保存失败当作客户端缺陷，不搭建模拟 SDK 来冒充真实持久化；真实保存由外部客户端另测。phone.png 展示最终发布版本的正常列表，editor.png 展示新增/编辑表单。通过工具确认正式发布后结束，不要求宽屏检查，不要反复读全量源码。"
	return prompt
}

type realAppSkillEvidence struct {
	LoadedSkills map[string]uint64 `json:"loadedSkills"`
	ReadFiles    map[string]uint64 `json:"readFiles"`
	CheckedTools map[string]uint64 `json:"checkedTools"`
	FirstBuild   uint64            `json:"firstBuild"`
}

// Count completed tool results, not catalog entries, requested calls or a model's
// claim that it read a Skill. Sequence numbers preserve pre-build loading order.
func collectAppSkillEvidence(journal []byte) (realAppSkillEvidence, error) {
	evidence := realAppSkillEvidence{LoadedSkills: map[string]uint64{}, ReadFiles: map[string]uint64{}, CheckedTools: map[string]uint64{}}
	type call struct {
		Name string
		Args struct{ Name, Path, Operation, Command string }
	}
	calls := map[string]call{}
	for _, line := range bytes.Split(journal, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var e struct {
			Type string
			Seq  uint64
			Data struct {
				Name, CallID, Arguments string
				Message                 struct {
					ToolCallID string
					IsError    bool
					Content    []struct{ Type, Text string }
				}
			}
		}
		if err := json.Unmarshal(line, &e); err != nil {
			return evidence, fmt.Errorf("invalid evaluation journal: %w", err)
		}
		if e.Type == "tool/call" {
			c := call{Name: e.Data.Name}
			if err := json.Unmarshal([]byte(e.Data.Arguments), &c.Args); err != nil {
				continue
			}
			calls[e.Data.CallID] = c
			if c.Name == "app" && c.Args.Operation == "publish" && evidence.FirstBuild == 0 {
				evidence.FirstBuild = e.Seq
			}
		}
		if e.Type != "tool/result" || e.Data.Message.IsError {
			continue
		}
		c, ok := calls[e.Data.Message.ToolCallID]
		if !ok {
			continue
		}
		if len(e.Data.Message.Content) > 0 {
			if c.Name == "readimage" {
				evidence.CheckedTools["readimage"] = e.Seq
			}
			if c.Name == "shellexecute" && strings.Contains(c.Args.Command, "agent-browser") {
				evidence.CheckedTools["shellexecute"] = e.Seq
			}
		}
		var content strings.Builder
		for _, part := range e.Data.Message.Content {
			content.WriteString(part.Text)
		}
		if c.Name == "skill" && strings.Contains(content.String(), `<skill_content name="`+c.Args.Name+`">`) {
			if evidence.LoadedSkills[c.Args.Name] == 0 {
				evidence.LoadedSkills[c.Args.Name] = e.Seq
			}
		}
		if c.Name == "readfile" && strings.Contains(content.String(), "<content>") {
			p := path.Clean(c.Args.Path)
			if evidence.ReadFiles[p] == 0 {
				evidence.ReadFiles[p] = e.Seq
			}
		}
	}
	return evidence, nil
}

func realAppJournalSeq(journal []byte) uint64 {
	var latest uint64
	for _, line := range bytes.Split(journal, []byte("\n")) {
		var e struct{ Seq uint64 }
		if json.Unmarshal(line, &e) == nil && e.Seq > latest {
			latest = e.Seq
		}
	}
	return latest
}
func realAppJournalAfter(journal []byte, after uint64) []byte {
	var out bytes.Buffer
	for _, line := range bytes.Split(journal, []byte("\n")) {
		var e struct{ Seq uint64 }
		if json.Unmarshal(line, &e) == nil && e.Seq > after {
			out.Write(line)
			out.WriteByte('\n')
		}
	}
	return out.Bytes()
}
