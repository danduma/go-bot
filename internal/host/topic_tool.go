package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/internal/topics"
)

// LocalToolSource layers bypass assembly's inherited-tool filter. Keep the
// owner's selection here, and leave channel tool grants unchanged.
func topicTools(service *topics.Service, selection agentpreset.Selection, events ...func(string, any)) []agent.Tool {
	if service == nil || !selection.Allows("topics", agentpreset.BuiltinToolSource("topics")) {
		return nil
	}
	tool := topicTool{service: service}
	if len(events) > 0 {
		tool.publish = events[0]
	}
	return []agent.Tool{tool}
}

type topicTool struct {
	service *topics.Service
	publish func(string, any)
}
type topicToolArgs struct {
	Action string `json:"action"`
	Name   string `json:"name"`
	Slug   string `json:"slug"`
}

func (topicTool) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "topics", Description: `List, create or rename the owner's topics. A topic is an ordinary personal chat with its own lasting notes and chats. List returns active topics with immutable slugs and chat IDs. Create one when the owner asks. When a subject keeps returning in the main chat, offer a topic and create it if the owner wants it. Rename changes its name while keeping its slug, notes and chat.
Save lasting facts in the memory tool under their subject, including facts learned in the main chat: place topics/<slug>. In a topic or one of its chats, use that topic's folder for facts about it. Facts about another subject go in that subject's folder; global preferences go in me. Use the listed slug rather than deriving it from the title. @ followed by a topic name brings its notes and rules into the current chat.`, Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["list","create","rename"]},"name":{"type":"string","description":"create or rename: topic name, including spaces."},"slug":{"type":"string","description":"rename: immutable slug returned by list or create."}}}`)}
}

func decodeTopicTool(raw json.RawMessage) (topicToolArgs, error) {
	var args topicToolArgs
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return args, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return args, fmt.Errorf("topics needs one argument object")
	}
	switch args.Action {
	case "list":
		return args, nil
	case "create", "rename":
		if strings.TrimSpace(args.Name) == "" {
			return args, fmt.Errorf("topics %s needs name", args.Action)
		}
		if args.Action == "rename" && strings.TrimSpace(args.Slug) == "" {
			return args, fmt.Errorf("topics rename needs slug")
		}
		return args, nil
	}
	return args, fmt.Errorf("topics action must be list, create or rename")
}
func (topicTool) Validate(raw json.RawMessage) error { _, err := decodeTopicTool(raw); return err }
func (t topicTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	args, err := decodeTopicTool(raw)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var result any
	switch args.Action {
	case "list":
		result, err = t.service.List(false)
	case "create":
		result, err = t.service.Create(ctx, args.Name)
	case "rename":
		result, err = t.service.Rename(ctx, args.Slug, args.Name)
	}
	if err != nil {
		return "", err
	}
	if args.Action != "list" && t.publish != nil {
		t.publish("topics.changed", result)
	}
	data, err := json.Marshal(result)
	return string(data), err
}
