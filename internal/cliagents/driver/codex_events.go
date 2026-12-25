package driver

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// codexItem holds what Kami needs of the steps of a turn. A later version can add kinds
// and fields; those are passed over.
type codexItem struct {
	Type, ID, Text, Status string
	ClientID               string
	// Of a message of the user, a list of parts. Reasoning uses the name for strings.
	Content json.RawMessage

	Command          string
	CommandActions   []struct{ Command string }
	ProcessID        string
	AggregatedOutput string

	Changes []struct{ Path, Diff string }

	Server, Tool string
	Arguments    json.RawMessage
	Result       *struct {
		Content           []struct{ Text string }
		StructuredContent json.RawMessage
	}
	Error *struct{ Message string }

	Query, Path, Prompt string
	AgentsStates        json.RawMessage // what its helpers answered
}

// details are what the conversation has of a tool besides its text and output. Some, such
// as the query of a search, are known only at the end.
func (i codexItem) details() json.RawMessage {
	all := []any{i.Command, i.Changes, i.Arguments, i.Query, i.Path, i.Prompt, i.AgentsStates}
	if i.Result != nil {
		all = append(all, i.Result.StructuredContent)
	}
	data, _ := json.Marshal(all)
	return data
}

// said returns the text of a message of the user.
func (i codexItem) said() string {
	var parts []struct{ Text string }
	_ = json.Unmarshal(i.Content, &parts)
	var texts []string
	for _, part := range parts {
		if part.Text != "" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// tool describes a step that is the use of a tool.
func (i codexItem) tool() (rpcTool, bool) {
	tool := rpcTool{label: i.Type, more: i.details()}
	switch i.Type {
	case "commandExecution":
		// The command itself, without the shell around it.
		tool.label, tool.text, tool.process = "shell", i.Command, i.ProcessID
		if len(i.CommandActions) == 1 && i.CommandActions[0].Command != "" {
			tool.text = i.CommandActions[0].Command
		}
	case "fileChange":
		var paths []string
		for _, change := range i.Changes {
			paths = append(paths, change.Path)
		}
		tool.label, tool.text = "edit", strings.Join(paths, "\n")
	case "mcpToolCall":
		tool.label, tool.text = i.Server+"."+i.Tool, string(i.Arguments)
	case "dynamicToolCall":
		tool.label, tool.text = i.Tool, string(i.Arguments)
	case "collabAgentToolCall":
		tool.label, tool.text = i.Tool, i.Prompt
	case "webSearch":
		tool.text = i.Query
	case "imageView", "imageGeneration":
		tool.text = i.Path
	default:
		return tool, false
	}
	return tool, true
}

func (i codexItem) output() string {
	if i.Error != nil {
		return i.Error.Message
	}
	if i.Result != nil {
		var texts []string
		for _, part := range i.Result.Content {
			texts = append(texts, part.Text)
		}
		return strings.Join(texts, "\n")
	}
	return i.AggregatedOutput
}

type codexTokens struct{ TotalTokens, InputTokens, CachedInputTokens, OutputTokens int64 }

func (c *codex) notified(method string, params json.RawMessage) {
	var about struct{ ThreadID, TurnID string }
	if json.Unmarshal(params, &about) != nil || about.ThreadID != "" && about.ThreadID != c.thread {
		return // Another conversation is a helper that Codex started itself.
	}
	s := c.session
	ours := c.turn != nil && about.TurnID == c.turn.id
	switch method {
	case "turn/started":
		var line struct{ Turn codexTurn }
		if c.take(params, &line) {
			c.begin(line.Turn.ID)
		}
	case "turn/completed":
		c.completed(params)
	case "item/started", "item/completed":
		var line struct{ Item codexItem }
		if c.take(params, &line) {
			c.step(line.Item, about.TurnID, method == "item/completed")
		}
	case "item/agentMessage/delta", "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		var line struct{ ItemID, Delta string }
		if !ours || !c.take(params, &line) || line.Delta == "" {
			return
		}
		kind := Reasoning
		if method == "item/agentMessage/delta" {
			kind = Text
		}
		s.tell(Event{Kind: kind, TurnID: about.TurnID, MessageID: line.ItemID, Text: line.Delta})
	case "thread/tokenUsage/updated":
		var line struct {
			TokenUsage struct{ Total, Last codexTokens }
		}
		if !c.take(params, &line) {
			return
		}
		// The same count can come twice, and the one of the past comes with a resume.
		last, repeated := line.TokenUsage.Last, line.TokenUsage.Total.TotalTokens == c.total
		c.total = line.TokenUsage.Total.TotalTokens
		if ours && !repeated {
			if c.turn.usage == nil {
				c.turn.usage = &Usage{}
			}
			c.turn.usage.Input += last.InputTokens - last.CachedInputTokens
			c.turn.usage.CachedInput += last.CachedInputTokens
			c.turn.usage.Output += last.OutputTokens
			c.turn.context = last.TotalTokens
		}
	case "account/rateLimits/updated":
		var line struct{ RateLimits codexLimits }
		if c.take(params, &line) {
			if quota := line.RateLimits.quota(); quota.Known {
				s.tell(Event{Kind: QuotaChanged, TurnID: c.turnID(), Quota: &quota})
			}
		}
	case "error":
		var line struct {
			Error     codexError
			WillRetry bool
		}
		// Without another try, the end of the turn says the same.
		if ours && c.take(params, &line) && line.WillRetry {
			text := line.Error.Message
			if line.Error.AdditionalDetails != "" {
				text += ": " + line.Error.AdditionalDetails
			}
			s.tell(Event{Kind: Notice, TurnID: about.TurnID, Text: text, Failure: newFailure(line.Error.code(), text)})
		}
	case "warning":
		var line struct{ Message string }
		if c.take(params, &line) {
			c.note(line.Message)
		}
	case "model/rerouted":
		var line struct{ FromModel, ToModel string }
		if c.take(params, &line) {
			c.note(fmt.Sprintf("Codex uses %s in place of %s", line.ToModel, line.FromModel))
		}
	case "mcpServer/startupStatus/updated":
		var line struct{ Name, Status string }
		if c.take(params, &line) && line.Name == "kami" && line.Status == "failed" {
			c.note("Codex could not start Kami's tools")
		}
	}
}

func (c *codex) step(item codexItem, turn string, ended bool) {
	if item.Type == "userMessage" {
		// When this step has ended, the message is in Codex's own record too.
		if m := c.find(item.ClientID); m != nil && ended {
			c.begin(turn)
			c.prove(m, turn)
		}
		return
	}
	if tool, ok := item.tool(); ok {
		if c.turnID() == turn {
			c.startTool(item.ID, tool)
		}
		if ended {
			outcome := Completed
			if item.Status == "failed" || item.Status == "declined" {
				outcome = Failed
			}
			c.endTool(item.ID, item.output(), outcome, tool.more)
		}
		return
	}
	if item.Type == "agentMessage" && ended && item.Text != "" && c.turnID() == turn {
		c.session.tell(Event{Kind: Said, TurnID: turn, MessageID: item.ID, Text: item.Text})
	}
}

func (c *codex) completed(params json.RawMessage) {
	var line struct{ Turn codexTurn }
	readable := c.take(params, &line)
	if c.turn == nil || readable && line.Turn.ID != c.turn.id {
		return
	}
	turn := c.turn
	c.stopping = false
	behind := false
	for id, tool := range turn.tools {
		if tool.process == "" {
			continue
		}
		if turn.interrupted {
			// Codex leaves the commands of an interrupted turn running.
			c.call("thread/backgroundTerminals/terminate", object{"threadId": c.thread, "processId": tool.process}, func(json.RawMessage, *rpcError) {})
			continue
		}
		c.background[id] = tool
		delete(turn.tools, id)
		behind = true
	}
	for _, m := range slices.Clone(c.waiting) {
		if m.turn == turn.id {
			c.look(m)
		}
	}
	switch status := line.Turn.Status; {
	case !readable:
		c.finish(Failed, fail(ProtocolError, "Codex ended the turn in a way that Kami could not read: "+c.unreadable, nil))
	case status == "completed":
		c.finish(Completed, nil)
	case status == "interrupted":
		c.finish(Cancelled, nil)
	default:
		problem := codexError{Message: "Codex ended the turn as " + status}
		if line.Turn.Error != nil {
			problem = *line.Turn.Error
		}
		c.finish(Failed, fail(problem.code(), problem.Message, nil))
	}
	if behind {
		c.tellBackground()
	}
}

type codexError struct {
	Message, AdditionalDetails string
	CodexErrorInfo             json.RawMessage // a name, or an object with one name
}

// code sorts failures by what Kami can do about them.
func (e codexError) code() string {
	var kind string
	var status int
	if json.Unmarshal(e.CodexErrorInfo, &kind) != nil {
		var named map[string]struct{ HTTPStatusCode *int }
		_ = json.Unmarshal(e.CodexErrorInfo, &named)
		for name, detail := range named {
			if kind = name; detail.HTTPStatusCode != nil {
				status = *detail.HTTPStatusCode
			}
		}
	}
	switch {
	case kind == "usageLimitExceeded" || kind == "sessionBudgetExceeded" || strings.HasSuffix(kind, "SpendLimitExceeded") || status == 402:
		return QuotaUsedUp
	case kind == "unauthorized" || status == 401 || status == 403:
		return SignInNeeded
	case kind == "rateLimitExceeded" || status == 429:
		return RateLimited
	case kind == "modelNotFound":
		return ModelUnavailable
	case kind == "contextWindowExceeded":
		return ContextFull
	case slices.Contains([]string{"serverOverloaded", "internalServerError", "flexUnavailable", "policyCapacityUnavailable"}, kind) || status >= 500:
		return Unavailable
	case status == 0 && slices.Contains([]string{"httpConnectionFailed", "responseStreamConnectionFailed", "responseStreamDisconnected", "responseTooManyFailedAttempts"}, kind):
		return NetworkDown
	}
	return ExecutionFailed
}
