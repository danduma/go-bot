package proactive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/google/uuid"
	"kami/harness/agent"
)

type backgroundTool struct {
	service *Service
	name    string
}

func (s *Service) Tools() []agent.Tool {
	return []agent.Tool{backgroundTool{s, "background_progress"}, backgroundTool{s, "send_to_main"}}
}

func (t backgroundTool) Spec() agent.ToolSpec {
	if t.name == "send_to_main" {
		return agent.ToolSpec{Name: t.name, Description: "Send useful information to the user's main conversation now. Use for meaningful findings, completed work, timely changes, or decisions requiring the user. Focus on the user's affairs and actual progress, with useful sources and uncertainty, so the conversation can continue naturally. Accepted means the main conversation durably received the message, not that the main Agent or user has replied. Ordinary background output is private to your history.", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"message":{"type":"string","minLength":1,"maxLength":8000}},"required":["message"]}`)}
	}
	return agent.ToolSpec{Name: t.name, Description: "Manage future background progress: opportunities for this same Agent to continue useful work, including execution, content maintenance, research, and follow-up. Create multiple independent arrangements, update an existing one when plans change, list, or cancel. Before ending every run, you must list current arrangements and ensure at least one future arrangement remains; keep suitable future arrangements, or create or update them as needed. at is an absolute future RFC3339 time with timezone; purpose explains what to advance and why. Due arrangements are consumed after a successful run unless rescheduled and do not count as future follow-up. Confirm the future arrangement from successful tool results. These are autonomous background arrangements, not user reminder tasks.", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"operation":{"type":"string","enum":["create","list","update","cancel"]},"id":{"type":"string"},"at":{"type":"string"},"purpose":{"type":"string","maxLength":4000}},"required":["operation"]}`)}
}

type toolInput struct {
	Operation string `json:"operation"`
	ID        string `json:"id,omitempty"`
	At        string `json:"at,omitempty"`
	Purpose   string `json:"purpose,omitempty"`
	Message   string `json:"message,omitempty"`
}

func (t backgroundTool) decode(raw json.RawMessage) (toolInput, error) {
	var input toolInput
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF {
		return input, errors.New("invalid background tool arguments")
	}
	if t.name == "send_to_main" {
		if strings.TrimSpace(input.Message) == "" || len([]rune(input.Message)) > 8000 || input.Operation != "" || input.ID != "" || input.At != "" || input.Purpose != "" {
			return input, errors.New("send_to_main requires only a nonempty message of at most 8000 characters")
		}
		return input, nil
	}
	if input.Message != "" {
		return input, errors.New("background_progress does not accept message")
	}
	switch input.Operation {
	case "list":
		if input.ID != "" || input.At != "" || input.Purpose != "" {
			return input, errors.New("list accepts only operation")
		}
	case "create":
		if input.ID != "" || input.At == "" || strings.TrimSpace(input.Purpose) == "" {
			return input, errors.New("create requires at and purpose; omit id")
		}
	case "update":
		if input.ID == "" || (input.At == "" && input.Purpose == "") {
			return input, errors.New("update requires id and at or purpose")
		}
	case "cancel":
		if input.ID == "" || input.At != "" || input.Purpose != "" {
			return input, errors.New("cancel requires only id")
		}
	default:
		return input, errors.New("unknown background progress operation")
	}
	return input, nil
}

func (t backgroundTool) Validate(raw json.RawMessage) error { _, err := t.decode(raw); return err }

func (t backgroundTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	input, err := t.decode(raw)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	callID, _ := agent.ToolCallIDFromContext(ctx)
	state := t.service.Snapshot()
	if callID == "" {
		callID = uuid.NewString()
	}
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("background/"+state.SessionID+"/"+t.name+"/"+callID)).String()
	var result any
	if t.name == "send_to_main" {
		var message Message
		message, err = t.service.SendToMain(ctx, id, input.Message)
		result = map[string]any{"messageId": message.ID, "accepted": err == nil}
	} else {
		if input.Operation == "create" {
			input.ID = id
		}
		result, err = t.service.ManageProgress(input.Operation, input.ID, input.At, input.Purpose)
	}
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(result)
	return string(data), err
}
