package proactive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"kami/harness/agent"
)

type backgroundTool struct {
	service *Service
	name    string
}

func (s *Service) Tools() []agent.Tool {
	return []agent.Tool{backgroundTool{s, "background_progress"}, messageOwnerTool{s}, stayQuietTool{}}
}

func (t backgroundTool) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: t.name, Description: "Manage future background progress: opportunities for this same Agent to continue useful work, including execution, content maintenance, research, and follow-up. Create multiple independent arrangements, update an existing one when plans change, list, or cancel. Before ending every run, you must list current arrangements and ensure at least one future arrangement remains; keep suitable future arrangements, or create or update them as needed. at is an absolute future RFC3339 time with timezone; purpose explains what to advance and why. Due arrangements are consumed after a successful run unless rescheduled and do not count as future follow-up. Confirm the future arrangement from successful tool results. These are autonomous background arrangements, not user reminder tasks.", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"operation":{"type":"string","enum":["create","list","update","cancel"]},"id":{"type":"string"},"at":{"type":"string"},"purpose":{"type":"string","maxLength":4000}},"required":["operation"]}`)}
}

type toolInput struct {
	Operation string `json:"operation"`
	ID        string `json:"id,omitempty"`
	At        string `json:"at,omitempty"`
	Purpose   string `json:"purpose,omitempty"`
}

func (t backgroundTool) decode(raw json.RawMessage) (toolInput, error) {
	var input toolInput
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF {
		return input, errors.New("invalid background tool arguments")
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
	if input.Operation == "create" {
		input.ID = t.service.callID(ctx, t.name)
	}
	result, err := t.service.ManageProgress(input.Operation, input.ID, input.At, input.Purpose)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(result)
	return string(data), err
}

// callID stays the same when a call is repeated.
func (s *Service) callID(ctx context.Context, tool string) string {
	call, _ := agent.ToolCallIDFromContext(ctx)
	if call == "" {
		call = uuid.NewString()
	}
	return CallID(s.Snapshot().SessionID, tool, call)
}

// CallID is the ID of what a call of the background Agent makes.
func CallID(session, tool, call string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("background/"+session+"/"+tool+"/"+call)).String()
}

func decodeStrictly(raw json.RawMessage, into any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("invalid arguments: more than one object")
	}
	return nil
}

// MessageOwnerTool is the name of the tool that writes to the owner.
const MessageOwnerTool = "message_owner"

type messageOwnerTool struct{ service *Service }

type messageOwnerInput struct {
	Text      string   `json:"text"`
	Topic     string   `json:"topic"`
	Duty      string   `json:"duty"`
	Important *bool    `json:"important"`
	Chance    *float64 `json:"chance"`
	Reason    string   `json:"reason"`
}

func (messageOwnerTool) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: MessageOwnerTool, Description: "Tell the user something now: a finding, a change, a reminder, the result of a duty, or a decision that is theirs. Say what happened, what it means for them, what you have done, and your sources. With a topic the message goes to that topic's chat, quietly. If it is also important, the main chat gets one short line that links to it, and the phone shows a notification. Without a topic it goes to the main chat. If something new came in meanwhile, you get that instead and nothing is sent: look at it, and call again if the message is still right. Accepted means that it will arrive once, not that the user has read it. Your ordinary output stays private.",
		Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["text","important","chance","reason"],"properties":{"text":{"type":"string","minLength":1,"maxLength":8000},"topic":{"type":"string","description":"Slug or name of the topic it belongs to. Leave it out only if it belongs to none."},"duty":{"type":"string","description":"path of the standing duty whose result this is. It goes to that duty's topic."},"important":{"type":"boolean","description":"The user would want to act or decide, or would be upset to learn it late"},"chance":{"type":"number","minimum":0,"maximum":1,"description":"How likely it is that the user would want to know"},"reason":{"type":"string","minLength":1,"maxLength":1000,"description":"Why you think so. The user does not see it."}}}`)}
}

func (messageOwnerTool) decode(raw json.RawMessage) (OwnerMessage, error) {
	var in messageOwnerInput
	if err := decodeStrictly(raw, &in); err != nil {
		return OwnerMessage{}, err
	}
	switch {
	case strings.TrimSpace(in.Text) == "" || len([]rune(in.Text)) > maxOwnerMessage:
		return OwnerMessage{}, errors.New("text must contain 1–8000 characters")
	case in.Important == nil:
		return OwnerMessage{}, errors.New("say whether it is important")
	case in.Chance == nil || *in.Chance < 0 || *in.Chance > 1:
		return OwnerMessage{}, errors.New("chance goes from 0 to 1")
	}
	return OwnerMessage{Text: in.Text, Topic: strings.TrimSpace(in.Topic), Duty: strings.TrimSpace(in.Duty), Important: *in.Important, Chance: *in.Chance, Reason: in.Reason}, nil
}

func (t messageOwnerTool) Validate(raw json.RawMessage) error { _, err := t.decode(raw); return err }

func (t messageOwnerTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	m, err := t.decode(raw)
	if err != nil {
		return "", err
	}
	m.ID = t.service.callID(ctx, MessageOwnerTool)
	news, err := t.service.MessageOwner(ctx, m)
	if err != nil {
		return "", err
	}
	if news != "" {
		return news, nil
	}
	data, err := json.Marshal(map[string]any{"messageId": m.ID, "accepted": true})
	return string(data), err
}

// stayQuietTool records what the Agent decided not to tell, so that it can be judged later.
type stayQuietTool struct{}

type stayQuietInput struct {
	Items []struct {
		Item   string   `json:"item"`
		Chance *float64 `json:"chance"`
		Reason string   `json:"reason"`
	} `json:"items"`
}

func (stayQuietTool) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "stay_quiet", Description: "Record what you looked at in this run and decided not to tell the user: each new mail, event or other item, with how likely it is that they would want to know. The user does not see it.",
		Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["items"],"properties":{"items":{"type":"array","minItems":1,"items":{"type":"object","additionalProperties":false,"required":["item","chance"],"properties":{"item":{"type":"string","description":"Its ID, or a few words"},"chance":{"type":"number","minimum":0,"maximum":1},"reason":{"type":"string"}}}}}}`)}
}

func (stayQuietTool) decode(raw json.RawMessage) (in stayQuietInput, err error) {
	if err := decodeStrictly(raw, &in); err != nil {
		return in, err
	}
	if len(in.Items) == 0 {
		return in, errors.New("name at least one item")
	}
	for _, each := range in.Items {
		if each.Chance == nil || *each.Chance < 0 || *each.Chance > 1 {
			return in, errors.New("every item needs a chance from 0 to 1")
		}
	}
	return in, nil
}

func (t stayQuietTool) Validate(raw json.RawMessage) error { _, err := t.decode(raw); return err }

func (t stayQuietTool) Execute(_ context.Context, raw json.RawMessage) (string, error) {
	in, err := t.decode(raw)
	if err != nil {
		return "", err
	}
	for _, each := range in.Items { // The items themselves are in the Agent's own history.
		slog.Info("message.quiet", "chance", *each.Chance)
	}
	return `{"recorded":true}`, nil
}
