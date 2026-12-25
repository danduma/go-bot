package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Codex runs `codex app-server`, one process for a session. The recordings in
// testdata/codex show what the real program says; rpc_record_test.go makes them.
type Codex struct{}

var _ Driver = Codex{}

const usualRest = 5 * time.Minute

func (Codex) Open(ctx context.Context, o Options) (Conn, error) { return openCodex(ctx, o, usualRest) }

func openCodex(ctx context.Context, o Options, rest time.Duration) (Conn, error) {
	s, err := openRPC(ctx, "Codex", o, rest, func(p *rpcProcess) rpcDialect { return &codex{rpcProcess: p} })
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (Codex) Check(ctx context.Context, env Environment) error { return CheckCodex(ctx, env) }

func (Codex) Models(ctx context.Context, env Environment) ([]Model, error) {
	return ReadModels(ctx, "codex", env)
}

func (Codex) Quota(ctx context.Context, env Environment) (Quota, error) {
	var answer struct {
		Allowed *bool                  `json:"ordinaryUsageAllowed"`
		Main    codexLimits            `json:"rateLimits"`
		All     map[string]codexLimits `json:"rateLimitsByLimitId"`
	}
	err := catalogueRPC(ctx, env, []string{"app-server"}, func(call func(string, any, any) error) error {
		if err := call("initialize", codexHello, &json.RawMessage{}); err != nil {
			return err
		}
		if err := call("initialized", nil, nil); err != nil {
			return err
		}
		return call("account/rateLimits/read", nil, &answer)
	})
	if err != nil {
		if strings.Contains(err.Error(), "authentication required") {
			return Quota{}, fail(SignInNeeded, "", err)
		}
		return Quota{}, err
	}
	quota := answer.Main.quota()
	for id, limits := range answer.All {
		if id != answer.Main.ID {
			quota.Windows = append(quota.Windows, limits.quota().Windows...)
		}
	}
	slices.SortFunc(quota.Windows, func(a, b Window) int { return strings.Compare(a.Name, b.Name) })
	quota.Known = len(quota.Windows) > 0
	if answer.Allowed != nil {
		quota.Blocked = !*answer.Allowed
	}
	return quota, nil
}

var codexHello = object{"clientInfo": object{"name": "kami", "version": "1"}, "capabilities": object{"experimentalApi": true}}

// codexLimits is one meter. Most accounts have only the one called codex, and a model
// can have another. Some plans have one window, others two.
type codexLimits struct {
	ID                 string `json:"limitId"`
	Name               string `json:"limitName"`
	Plan               string `json:"planType"`
	Reached            string `json:"rateLimitReachedType"`
	Primary, Secondary *codexWindow
}

type codexWindow struct {
	UsedPercent float64
	Minutes     int64 `json:"windowDurationMins"`
	ResetsAt    int64
}

func (l codexLimits) quota() Quota {
	main := l.ID == "" || l.ID == "codex"
	quota := Quota{Plan: l.Plan, CheckedAt: time.Now(), Blocked: main && l.Reached != ""}
	for _, limit := range []*codexWindow{l.Primary, l.Secondary} {
		if limit == nil {
			continue
		}
		window := Window{UsedPercent: limit.UsedPercent, Partial: !main}
		switch minutes := limit.Minutes; {
		case minutes == 7*24*60:
			window.Name = "weekly"
		case minutes > 0 && minutes%(24*60) == 0:
			window.Name = fmt.Sprintf("%dd", minutes/(24*60))
		case minutes > 0 && minutes%60 == 0:
			window.Name = fmt.Sprintf("%dh", minutes/60)
		default:
			window.Name = fmt.Sprintf("%dm", minutes)
		}
		if !main {
			window.Name += " " + firstOf(l.Name, l.ID)
		}
		if limit.ResetsAt > 0 {
			window.ResetsAt = time.Unix(limit.ResetsAt, 0).UTC()
		}
		quota.Windows = append(quota.Windows, window)
		quota.Blocked = quota.Blocked || main && limit.UsedPercent >= 100
	}
	quota.Known = len(quota.Windows) > 0
	return quota
}

func firstOf(texts ...string) string {
	for _, text := range texts {
		if text != "" {
			return text
		}
	}
	return ""
}

// codex is the dialect of one process.
type codex struct {
	*rpcProcess
	thread   string
	stopping bool  // the turn's end was asked for
	total    int64 // tokens of the whole conversation, to tell a new count from a repeated one
}

// command offers Kami's tools, including the session argument needed when Codex
// filters the environment of its MCP subprocesses.
func (c *codex) command(env *Environment) []string {
	tools := c.session.options.Tools
	if tools.Command == "" {
		return []string{"app-server"}
	}
	names := []string{}
	env.Variables = slices.Clone(env.Variables)
	for _, entry := range tools.Variables {
		name, _, _ := strings.Cut(entry, "=")
		names = append(names, name)
		env.Variables = slices.DeleteFunc(env.Variables, func(other string) bool { return strings.HasPrefix(other, name+"=") })
		env.Variables = append(env.Variables, entry)
	}
	// JSON's strings and lists of them are also TOML's.
	toml := func(value any) string {
		data, _ := json.Marshal(value)
		return string(data)
	}
	return []string{"-c", "mcp_servers.kami.command=" + toml(tools.Command), "-c", "mcp_servers.kami.args=" + toml(append([]string{}, tools.Arguments...)),
		"-c", "mcp_servers.kami.env_vars=" + toml(names),
		"-c", fmt.Sprintf("mcp_servers.kami.tool_timeout_sec=%d", int(ToolTimeout/time.Second)), "app-server"}
}

func (c *codex) open(ctx context.Context, resume string) (string, error) {
	if err := c.ask(ctx, "initialize", codexHello, nil); err != nil {
		return "", codexRefusal(err)
	}
	c.session.mu.Lock()
	c.notify("initialized", nil)
	c.thread = resume
	c.session.mu.Unlock()
	o := c.session.options
	// Kami's own sandbox is around the whole process.
	params := object{"cwd": o.Workspace, "approvalPolicy": "never", "sandbox": "danger-full-access"}
	if o.Context != "" {
		params["developerInstructions"] = o.Context
	}
	if o.Model != "" {
		params["model"] = o.Model
	}
	method := "thread/start"
	if resume != "" {
		method, params["threadId"], params["excludeTurns"] = "thread/resume", resume, true
	}
	var opened struct{ Thread struct{ ID string } }
	if err := c.ask(ctx, method, params, &opened); err != nil {
		return "", codexRefusal(err)
	}
	if opened.Thread.ID == "" {
		return "", fail(ProtocolError, "Codex did not name the conversation", nil)
	}
	c.session.mu.Lock()
	c.thread = opened.Thread.ID
	c.session.mu.Unlock()
	return opened.Thread.ID, nil
}

// codexRefusal sorts the errors of requests. They all have the same number.
func codexRefusal(err error) error {
	var refusal *rpcError
	if !errors.As(err, &refusal) {
		return err
	}
	code := ExecutionFailed
	switch {
	case strings.Contains(refusal.Message, "no rollout found") || strings.Contains(refusal.Message, "thread not found"):
		code = SessionMissing
	case strings.Contains(refusal.Message, "authentication required"):
		code = SignInNeeded
	case refusal.Code == -32601 || refusal.Code == -32602 || strings.Contains(refusal.Message, "unknown variant"):
		code = ProtocolError
	}
	return fail(code, refusal.Message, refusal)
}

// pump sends one message at a time while no turn runs, because only the first can open
// one. Nothing joins a turn that is about to be stopped: Codex would accept the message
// and then lose it.
func (c *codex) pump() {
	c.stop()
	for _, m := range slices.Clone(c.waiting) {
		if m.sent && (c.turn == nil || m.interrupted) {
			return
		}
		if m.sent || m.late && c.turn != nil {
			continue
		}
		if c.turn != nil && c.turn.interrupted {
			return
		}
		m.sent = true
		params := object{"threadId": c.thread, "clientUserMessageId": m.ID, "input": codexInput(m.Message)}
		if c.turn != nil {
			params["expectedTurnId"] = c.turn.id
			c.call("turn/steer", params, func(result json.RawMessage, refusal *rpcError) { c.steered(m, result, refusal) })
			continue
		}
		if effort := c.session.options.Effort; effort != "" {
			params["effort"] = effort
		}
		c.call("turn/start", params, func(result json.RawMessage, refusal *rpcError) {
			var started struct{ Turn struct{ ID string } }
			if refusal != nil {
				c.reject(m, codexRefusal(refusal))
			} else if c.take(result, &started) {
				m.turn = started.Turn.ID
			}
		})
	}
}

func codexInput(m Message) []object {
	input := []object{}
	if text := withFiles(m.Text, m.Files); text != "" {
		input = append(input, object{"type": "text", "text": text, "text_elements": []object{}})
	}
	for _, path := range m.Images {
		input = append(input, object{"type": "localImage", "path": path})
	}
	return input
}

// steered hears whether a message may join the turn. That is not yet a proof: Codex
// takes it into the conversation at its next step, and loses it if the turn is
// interrupted before.
func (c *codex) steered(m *rpcMessage, result json.RawMessage, refusal *rpcError) {
	var accepted struct{ TurnID string }
	switch {
	case c.find(m.ID) == nil:
		// The conversation has it already.
	case refusal != nil && m.interrupted:
		c.refuse(m, nil)
	case refusal != nil:
		// The turn has ended, and the message opens the next one.
		m.sent, m.late = false, true
	case c.take(result, &accepted):
		if m.turn = accepted.TurnID; c.turnID() != m.turn {
			c.look(m)
		}
	}
}

// look finds out what became of a message whose turn has ended without it.
func (c *codex) look(m *rpcMessage) {
	c.call("thread/turns/list", object{"threadId": c.thread, "itemsView": "full", "sortDirection": "desc", "limit": 5}, func(result json.RawMessage, refusal *rpcError) {
		var page codexPage
		if c.find(m.ID) == nil {
			return
		}
		if refusal != nil || !c.take(result, &page) {
			c.refuse(m, fail(ProtocolError, "Codex did not say whether it has a message", nil))
			return
		}
		for _, turn := range page.Data {
			if slices.ContainsFunc(turn.Items, func(item codexItem) bool { return item.ClientID == m.ID }) {
				c.prove(m, turn.ID)
				return
			}
		}
		if m.interrupted {
			c.refuse(m, nil)
			return
		}
		m.sent, m.late, m.turn = false, true, ""
	})
}

func (c *codex) interrupt() { c.stop() }

// stop asks for the end of an interrupted turn. Codex refuses that until it has said that
// the turn has started, and perhaps for a moment longer; then the next line brings us
// here again.
func (c *codex) stop() {
	if c.turn == nil || !c.turn.interrupted || c.stopping {
		return
	}
	c.stopping = true
	turn := c.turn
	c.call("turn/interrupt", object{"threadId": c.thread, "turnId": turn.id}, func(_ json.RawMessage, refusal *rpcError) {
		if refusal != nil && c.turn == turn {
			c.stopping = false
		}
	})
}

func (c *codex) asked(string, json.RawMessage) (any, bool) { return nil, false }

type codexTurn struct {
	ID          string
	Items       []codexItem
	Status      string
	Error       *codexError
	CompletedAt *int64
}

type codexPage struct {
	Data       []codexTurn
	NextCursor string
}

func (c *codex) history(ctx context.Context) ([]Turn, error) {
	var turns []Turn
	for cursor := ""; ; {
		params := object{"threadId": c.thread, "itemsView": "full", "sortDirection": "asc"}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page codexPage
		err := c.ask(ctx, "thread/turns/list", params, &page)
		if refusal := (*rpcError)(nil); errors.As(err, &refusal) && strings.Contains(refusal.Message, "not materialized") {
			return nil, nil // It has had no message yet.
		}
		if err != nil {
			return nil, codexRefusal(err)
		}
		for _, row := range page.Data {
			turns = append(turns, row.turn())
		}
		if page.NextCursor == "" {
			return turns, nil
		}
		cursor = page.NextCursor
	}
}

func (t codexTurn) turn() Turn {
	turn := Turn{ID: t.ID}
	for _, item := range t.Items {
		switch item.Type {
		case "userMessage":
			turn.Messages = append(turn.Messages, HistoryMessage{ID: item.ClientID, Text: item.said()})
		case "agentMessage":
			turn.Final = item.Text
		}
	}
	switch {
	case t.Status == "completed":
		turn.Outcome = Completed
	case t.Status == "failed":
		turn.Outcome = Failed
	case t.Status == "interrupted" && t.CompletedAt != nil:
		turn.Outcome = Cancelled // Without a time, Codex was killed in the middle.
	}
	return turn
}
