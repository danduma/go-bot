package host

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"kami/enginebridge"
	"kami/harness/agent"
)

// cliQuestionMessage adds question replies to the existing chat tool. Other
// messages keep the native child path until the task tools replace it.
type cliQuestionMessage struct {
	fallback agent.Tool
	host     func() *hostCLIAgents
	parent   string
}

func (t cliQuestionMessage) Spec() agent.ToolSpec {
	spec := t.fallback.Spec()
	spec.Description += " To answer a CLI task's question, include its question_id."
	spec.Parameters = json.RawMessage(`{"type":"object","required":["agent_id","message"],"properties":{"agent_id":{"type":"string"},"message":{"type":"string"},"question_id":{"type":"string"}}}`)
	return spec
}

type cliQuestionReply struct {
	AgentID    string `json:"agent_id"`
	Message    string `json:"message"`
	QuestionID string `json:"question_id"`
}

func (t cliQuestionMessage) Validate(raw json.RawMessage) error {
	var reply cliQuestionReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return err
	}
	if reply.QuestionID == "" {
		return t.fallback.Validate(raw)
	}
	if reply.AgentID == "" || strings.TrimSpace(reply.Message) == "" {
		return fmt.Errorf("agent_id and message are required")
	}
	return nil
}
func (t cliQuestionMessage) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := t.Validate(raw); err != nil {
		return "", err
	}
	var reply cliQuestionReply
	_ = json.Unmarshal(raw, &reply)
	if reply.QuestionID == "" {
		return t.fallback.Execute(ctx, raw)
	}
	host := t.host()
	if host == nil {
		return "", fmt.Errorf("CLI agents are unavailable")
	}
	session, err := host.Engine.ToolSessionFor(ctx, enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: reply.AgentID})
	if err != nil {
		return "", err
	}
	answer := enginebridge.InteractionAnswer{ID: reply.QuestionID, Answers: map[string][]string{reply.QuestionID: {reply.Message}}}
	if err = answerCLIQuestion(ctx, host.Engine, t.parent, session, answer); err != nil {
		return "", err
	}
	return `{"message":"The answer was delivered"}`, nil
}
