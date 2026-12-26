package host

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/internal/topics"
)

// LocalToolSource layers bypass assembly's inherited-tool filter. Keep the
// owner's selection here, and leave channel tool grants unchanged.
func topicTools(service *topics.Service, duties *topics.Duties, selection agentpreset.Selection, events ...func(string, any)) []agent.Tool {
	if service == nil || !selection.Allows("topics", agentpreset.BuiltinToolSource("topics")) {
		return nil
	}
	tool := topicTool{service: service, duties: duties}
	if len(events) > 0 {
		tool.publish = events[0]
	}
	return []agent.Tool{tool}
}

type topicTool struct {
	service *topics.Service
	duties  *topics.Duties // absent for the background Agent, which may not set any
	publish func(string, any)
}
type topicToolArgs struct {
	Action string `json:"action"`
	Name   string `json:"name"`
	Slug   string `json:"slug"`

	Starter      string `json:"starter"`
	Duty         string `json:"duty"`
	Title        string `json:"title"`
	When         string `json:"when"`
	RRule        string `json:"rrule"`
	Instructions string `json:"instructions"`
	AskFirst     *bool  `json:"ask_first"`
	Paused       *bool  `json:"paused"`
}

const topicToolText = `List, create or rename the owner's topics. A topic is an ordinary personal chat with its own lasting notes and chats. List returns active topics with immutable slugs and chat IDs. Create one when the owner asks. When a subject keeps returning in the main chat, offer a topic and create it if the owner wants it. Rename changes its name while keeping its slug, notes and chat.
Save lasting facts in the memory tool under their subject, including facts learned in the main chat: place topics/<slug>. In a topic or one of its chats, use that topic's folder for facts about it. Facts about another subject go in that subject's folder; global preferences go in me. Use the listed slug rather than deriving it from the title. @ followed by a topic name brings its notes and rules into the current chat.`

const dutyToolText = `
A duty is work that you do in a topic or the main chat without being asked each time, such as "draft three posts every Monday". Set, change, pause or remove one only when the owner says so. List shows each topic's duties with their next run, last result and any problem.
set_duty: a new duty needs slug, title, instructions and when. With when "schedule" also give rrule in the owner's time zone; it runs in the topic's chat and your reply there is its result. With when "news" it is done when mail, calendar or another source brings something that fits. Instructions say what to do and, in the owner's words, what needs their approval first. Set ask_first when anything outside Kami needs approval: then every change in an account that cannot be undone waits for the owner's button. To change a duty, give duty and only what changes.
pause_duty: stops a duty; with paused false it goes on. remove_duty: deletes it.
The main chat has duties too, with the slug main; list shows it last. A morning or an evening message is one: say in its instructions what the user wants in it. It waits while the user is writing with you, and leaves out what they muted or have dealt with. If they tire of it, change or pause it.
A result with a problem means that the duty does not run; put it right or tell the owner.`

func (t topicTool) Spec() agent.ToolSpec {
	properties := map[string]any{
		"action": map[string]any{"type": "string", "enum": t.actions()},
		"name":   map[string]string{"type": "string", "description": "create or rename: topic name, including spaces."},
		"slug":   map[string]string{"type": "string", "description": "Immutable slug returned by list or create. rename and all duty actions need it. For duties, main is the main chat."},
	}
	text := topicToolText
	if t.duties != nil {
		text += dutyToolText
		var names []string
		starters, err := topics.Starters()
		if err != nil {
			slog.Error("read the topic starters", "error", err)
		}
		for _, starter := range starters {
			names = append(names, starter.Slug)
			text += "\nStarter " + starter.Slug + ": " + starter.Description
		}
		text += "\nCreate with starter returns suggested duties. Nothing runs yet: ask the owner which of them to turn on, then use set_duty for those, with the suggested times in the owner's time zone."
		word := func(text string) map[string]string {
			return map[string]string{"type": "string", "description": text}
		}
		properties["starter"] = map[string]any{"type": "string", "enum": names, "description": "create: a topic with suggested duties. Name may be left out."}
		properties["duty"] = word("set_duty, pause_duty, remove_duty: slug or path of an existing duty.")
		properties["title"] = word("set_duty: short name of up to 120 characters.")
		properties["when"] = map[string]any{"type": "string", "enum": []string{topics.OnSchedule, topics.OnNews}}
		properties["rrule"] = word("set_duty: RFC 5545 with exactly two lines: DTSTART (UTC Z or explicit IANA TZID), followed by RRULE.")
		properties["instructions"] = word("set_duty: what to do each time, and what needs approval first.")
		properties["ask_first"] = map[string]string{"type": "boolean"}
		properties["paused"] = map[string]string{"type": "boolean", "description": "pause_duty: false lets it go on. Default true."}
	}
	parameters, _ := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "required": []string{"action"}, "properties": properties})
	return agent.ToolSpec{Name: "topics", Description: text, Parameters: parameters}
}

func (t topicTool) actions() []string {
	actions := []string{"list", "create", "rename"}
	if t.duties != nil {
		actions = append(actions, "set_duty", "pause_duty", "remove_duty")
	}
	return actions
}

func (t topicTool) decode(raw json.RawMessage) (topicToolArgs, error) {
	var args topicToolArgs
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return args, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return args, fmt.Errorf("topics needs one argument object")
	}
	if !slices.Contains(t.actions(), args.Action) {
		return args, fmt.Errorf("topics action must be one of %s", strings.Join(t.actions(), ", "))
	}
	blank := func(text string) bool { return strings.TrimSpace(text) == "" }
	switch {
	case args.Action == "create" && blank(args.Name) && blank(args.Starter), args.Action == "rename" && blank(args.Name):
		return args, fmt.Errorf("topics %s needs name", args.Action)
	case args.Starter != "" && (args.Action != "create" || t.duties == nil):
		return args, fmt.Errorf("topics %s takes no starter", args.Action)
	case args.Action != "list" && args.Action != "create" && blank(args.Slug):
		return args, fmt.Errorf("topics %s needs slug", args.Action)
	case (args.Action == "pause_duty" || args.Action == "remove_duty") && blank(args.Duty):
		return args, fmt.Errorf("topics %s needs duty", args.Action)
	case args.Action == "set_duty" && blank(args.Duty) && blank(args.Title):
		return args, fmt.Errorf("topics set_duty needs title, or duty to change one")
	}
	return args, nil
}
func (t topicTool) Validate(raw json.RawMessage) error { _, err := t.decode(raw); return err }
func (t topicTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	args, err := t.decode(raw)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var result any
	switch args.Action {
	case "list":
		if t.duties != nil {
			result, err = t.duties.All(false)
		} else {
			result, err = t.service.List(false)
		}
	case "create":
		return t.create(ctx, args)
	case "rename":
		result, err = t.service.Rename(ctx, args.Slug, args.Name)
	case "set_duty":
		result, err = t.duties.Set(ctx, args.Slug, topics.DutyChange{Duty: args.Duty, Title: args.Title, When: args.When, Schedule: args.RRule,
			Instructions: args.Instructions, AskFirst: args.AskFirst, Paused: args.Paused})
	case "pause_duty":
		result, err = t.duties.Pause(ctx, args.Slug, args.Duty, args.Paused == nil || *args.Paused)
	case "remove_duty":
		err = t.duties.Remove(ctx, args.Slug, args.Duty)
		result = map[string]string{"removed": args.Duty}
	}
	if err != nil {
		return "", err
	}
	if args.Action == "rename" && t.publish != nil { // Duties tell of their changes themselves.
		t.publish("topics.changed", result)
	}
	data, err := json.Marshal(result)
	return string(data), err
}

func (t topicTool) create(ctx context.Context, args topicToolArgs) (string, error) {
	var starter topics.Starter
	if args.Starter != "" {
		var err error
		if starter, err = topics.StarterFor(args.Starter); err != nil {
			return "", err
		}
	}
	topic, err := t.service.Create(ctx, cmp.Or(strings.TrimSpace(args.Name), starter.Title))
	if err != nil {
		return "", err
	}
	if t.publish != nil {
		t.publish("topics.changed", topic)
	}
	var result any = topic
	if args.Starter != "" {
		result = struct {
			topics.Topic
			Advice string                 `json:"advice"`
			Duties []topics.SuggestedDuty `json:"suggestedDuties"`
		}{topic, starter.Advice, starter.Duties}
	}
	data, err := json.Marshal(result)
	return string(data), err
}
