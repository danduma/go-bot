package driver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Claude runs Claude Code: `claude -p`, one process for a session, which takes and
// writes lines of JSON. The recordings in testdata/claude show the format, and
// claude_record_linux_test.go makes them from the real program.
type Claude struct{}

var _ Driver = Claude{}

// claudeTools are switched off. Kami's own tool asks the owner. The others would wake
// the process later, and nothing tells Kami that they wait: the process would be closed
// as idle and the work forgotten. Kami has schedules of its own that last.
const claudeTools = "AskUserQuestion,CronCreate,CronDelete,CronList,ScheduleWakeup"

// claudeLines are the arguments for talking in lines.
var claudeLines = []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}

const claudeStart = time.Minute // to answer the first request

var usualTimes = claudeTimes{rest: 5 * time.Minute, settling: time.Second}

func (Claude) Open(ctx context.Context, o Options) (Conn, error) {
	return openClaude(ctx, o, usualTimes)
}

// Check goes through a turn as a task does it, signed out. No model is called: Claude
// Code itself answers that nobody is signed in.
func (Claude) Check(ctx context.Context, env Environment) error { return CheckClaude(ctx, env) }

func (Claude) Models(ctx context.Context, env Environment) ([]Model, error) {
	var answer struct{ Models []claudeModel }
	if err := askClaude(ctx, env, `{"subtype":"initialize"}`, &answer); err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(answer.Models))
	for _, m := range answer.Models {
		models = append(models, Model{ID: m.Value, Name: m.DisplayName, Description: m.Description, Efforts: m.SupportedEffortLevels, Default: m.Value == "default"})
	}
	if len(models) == 0 {
		return nil, fail(ProtocolError, "Claude Code named no models", nil)
	}
	return models, nil
}

type claudeModel struct {
	Value, DisplayName, Description string
	SupportedEffortLevels           []string
}

func (Claude) Quota(ctx context.Context, env Environment) (Quota, error) {
	var answer struct {
		Plan      string                     `json:"subscription_type"`
		Available bool                       `json:"rate_limits_available"`
		Limits    map[string]json.RawMessage `json:"rate_limits"`
	}
	if err := askClaude(ctx, env, `{"subtype":"get_usage","detached":true,"skip_behaviors":true}`, &answer); err != nil {
		return Quota{}, err
	}
	quota := Quota{Plan: answer.Plan, CheckedAt: time.Now()}
	for name, data := range answer.Limits {
		var limit struct {
			Utilization *float64
			ResetsAt    time.Time `json:"resets_at"`
		}
		// Beside the windows there are other things, such as credits.
		if json.Unmarshal(data, &limit) == nil && limit.Utilization != nil && !limit.ResetsAt.IsZero() {
			quota.add(name, *limit.Utilization, limit.ResetsAt)
		}
	}
	quota.Known = answer.Available && len(quota.Windows) > 0
	return quota, nil
}

// add takes a window by Claude's name for it, such as five_hour or seven_day_opus. One
// for a single kind of model does not block the account.
func (q *Quota) add(name string, percent float64, resets time.Time) {
	window := Window{Name: strings.ReplaceAll(name, "_", " "), UsedPercent: percent, ResetsAt: resets.UTC()}
	switch rest, weekly := strings.CutPrefix(window.Name, "seven day"); {
	case weekly:
		window.Name = "weekly" + rest
	case window.Name == "five hour":
		window.Name = "5h"
	}
	window.Partial = window.Name != "5h" && window.Name != "weekly"
	q.Windows = append(q.Windows, window)
	slices.SortFunc(q.Windows, func(a, b Window) int { return strings.Compare(a.Name, b.Name) })
	if percent >= 100 && !window.Partial {
		q.Blocked = true
	}
}

// askClaude makes one request to a process of its own, which leaves no conversation.
func askClaude(ctx context.Context, env Environment, request string, into any) error {
	const id = "kami-ask"
	line := `{"type":"control_request","request_id":"` + id + `","request":` + request + `}`
	return shake(ctx, env, line, func(line []byte) (bool, error) {
		var answer claudeLine
		if json.Unmarshal(line, &answer) != nil || answer.Type != "control_response" || answer.Response.RequestID != id {
			return false, nil
		}
		if answer.Response.Subtype != "success" {
			return false, fail(ProtocolError, "Claude Code refused a request: "+answer.Response.Error, nil)
		}
		if err := json.Unmarshal(answer.Response.Response, into); err != nil {
			return false, fail(ProtocolError, "", fmt.Errorf("read an answer of Claude Code: %w", err))
		}
		return true, nil
	}, append(slices.Clone(claudeLines), "--no-session-persistence")...)
}

// claudeArguments writes what a process needs into files and returns its arguments. The
// token of Kami's tools is in one of those files, because everybody on the computer can
// read the arguments of a program.
func claudeArguments(o Options, env Environment, id string, resume bool) ([]string, error) {
	folder := env.Tools
	if folder == "" {
		folder = env.Files // a check has only one folder
	}
	arguments := append(slices.Clone(claudeLines), "--include-partial-messages", "--replay-user-messages", "--strict-mcp-config",
		"--exclude-dynamic-system-prompt-sections", "--permission-mode", "bypassPermissions", "--disallowedTools", claudeTools)
	if o.Tools.Command != "" {
		variables := map[string]string{}
		for _, entry := range o.Tools.Variables {
			name, value, _ := strings.Cut(entry, "=")
			variables[name] = value
		}
		settings, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
			"kami": map[string]any{"type": "stdio", "command": o.Tools.Command, "args": append([]string{}, o.Tools.Arguments...), "env": variables},
		}})
		if err != nil {
			return nil, err
		}
		path := filepath.Join(folder, "claude-tools.json")
		if err := putFile(path, settings); err != nil {
			return nil, err
		}
		arguments = append(arguments, "--mcp-config", path)
	}
	if o.Context != "" {
		// Claude records its instructions once per conversation and then goes by the
		// record, until it has to sum up a conversation that has become too long.
		path := filepath.Join(folder, "claude-instructions.md")
		if err := putFile(path, []byte(o.Context)); err != nil {
			return nil, err
		}
		arguments = append(arguments, "--append-system-prompt-file", path)
	}
	// In one word, so that no name can be taken for another option.
	if o.Model != "" {
		arguments = append(arguments, "--model="+o.Model)
	}
	if o.Effort != "" {
		arguments = append(arguments, "--effort="+o.Effort)
	}
	if resume {
		return append(arguments, "--resume", id), nil
	}
	return append(arguments, "--session-id", id), nil
}

// putFile replaces a file without following a link in its place, which a program that
// may write in the folder could have made.
func putFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}

// largestImage is a little less than what the API takes. Claude makes larger ones
// smaller itself when it opens them.
const largestImage = 3_500_000

// claudeMessage writes a message as a line for Claude.
func claudeMessage(m Message) ([]byte, error) {
	if id, err := uuid.Parse(m.ID); err != nil || id.String() != m.ID {
		return nil, fmt.Errorf("a message for Claude needs a UUID, not %q", m.ID)
	}
	type object = map[string]any
	text, files, images := m.Text, slices.Clone(m.Files), []object{}
	for _, path := range m.Images {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		kind := http.DetectContentType(data)
		if len(data) > largestImage || !slices.Contains([]string{"image/png", "image/jpeg", "image/gif", "image/webp"}, kind) {
			files = append(files, path)
			continue
		}
		images = append(images, object{"type": "image", "source": object{"type": "base64", "media_type": kind, "data": base64.StdEncoding.EncodeToString(data)}})
	}
	if len(files) > 0 {
		text += "\n\nAttached files:\n- " + strings.Join(files, "\n- ")
	}
	if strings.HasPrefix(text, "/") {
		// It is a message, not a command. "/clear" would throw the conversation away.
		text = " " + text
	}
	if strings.TrimSpace(text) == "" && len(images) == 0 {
		return nil, errors.New("a message for Claude is empty")
	}
	var content any = text
	if len(images) > 0 {
		if strings.TrimSpace(text) != "" {
			images = append(images, object{"type": "text", "text": text})
		}
		content = images
	}
	return json.Marshal(object{"type": "user", "uuid": m.ID, "session_id": "", "parent_tool_use_id": nil, "message": object{"role": "user", "content": content}})
}
