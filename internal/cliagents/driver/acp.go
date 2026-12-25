package driver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

// ACP runs a CLI that speaks the Agent Client Protocol, version 1: `agy acp`. Only the
// methods that Kami uses are here. The recordings in testdata/agy show what the real
// program says; rpc_record_test.go makes them.
type ACP struct{}

var _ Driver = ACP{}

func (ACP) Open(ctx context.Context, o Options) (Conn, error) { return openACP(ctx, o, usualRest) }

func openACP(ctx context.Context, o Options, rest time.Duration) (Conn, error) {
	s, err := openRPC(ctx, "Antigravity", o, rest, func(p *rpcProcess) rpcDialect { return &acp{rpcProcess: p} })
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (ACP) Check(ctx context.Context, env Environment) error { return CheckACP(ctx, env) }

// Models asks for the efforts of each model too. They are offered only for the model
// that a session uses, so it is set to one after the other. No model is called.
func (ACP) Models(ctx context.Context, env Environment) (models []Model, err error) {
	err = catalogueRPC(ctx, env, []string{"acp"}, func(call func(string, any, any) error) error {
		if err := call("initialize", acpHello, &json.RawMessage{}); err != nil {
			return err
		}
		var session acpSession
		if err := call("session/new", object{"cwd": env.Files, "mcpServers": []any{}}, &session); err != nil {
			return err
		}
		offered := session.option("model")
		for _, choice := range offered.choices() {
			model := Model{ID: choice.Value, Name: choice.Name, Description: choice.Description, Default: choice.Value == offered.CurrentValue}
			var set acpSession
			if err := call("session/set_config_option", object{"sessionId": session.SessionID, "configId": offered.ID, "value": choice.Value}, &set); err != nil {
				return err
			}
			for _, effort := range set.option("thought_level").choices() {
				model.Efforts = append(model.Efforts, effort.Value)
			}
			models = append(models, model)
		}
		if len(models) == 0 {
			return fail(ProtocolError, "Antigravity named no models", nil)
		}
		return nil
	})
	if err != nil && strings.Contains(err.Error(), "Authentication required") {
		err = fail(SignInNeeded, "", err)
	}
	return models, err
}

// Quota is not read yet. `agy usage --json` answers only for a signed-in account, its
// format is not documented, and a guess could show a full quota that is empty.
func (ACP) Quota(context.Context, Environment) (Quota, error) {
	return Quota{}, errors.New("Kami cannot read the quota of Antigravity yet")
}

var acpHello = object{"protocolVersion": 1, "clientCapabilities": object{}}

type acpSession struct {
	SessionID     string
	ConfigOptions []acpOption
}

type acpOption struct {
	ID, Category, CurrentValue string
	Options                    []acpChoice
}

// acpChoice is a value, or a group of them.
type acpChoice struct {
	Value, Name, Description string
	Options                  []acpChoice
}

func (s acpSession) option(category string) acpOption {
	for _, option := range s.ConfigOptions {
		if option.Category == category || option.ID == category {
			return option
		}
	}
	return acpOption{}
}

func (o acpOption) choices() []acpChoice {
	var all []acpChoice
	for _, choice := range o.Options {
		if choice.Options != nil {
			all = append(all, choice.Options...)
		} else {
			all = append(all, choice)
		}
	}
	return all
}

// acp is the dialect of one process.
type acp struct {
	*rpcProcess
	id       string
	images   bool // can be sent
	preface  string
	loading  *acpReplay
	record   []Turn // the conversation so far, as the CLI would replay it
	prompts  []*acpPrompt
	stopping bool       // the end of all prompts was asked for
	refused  bool       // a prompt just now, though the turn goes on
	unsure   *acpPrompt // cancelled, and perhaps in the conversation
	seeking  bool       // the record is being read for messages that were cancelled
	writing  struct{ id, text string }
	// complaint is an error of the model, which agy writes in place of an answer.
	complaint string
}

// acpPrompt is a request that has not been answered. A turn lasts as long as there is
// one: a second prompt ends the first request at once and carries on its turn.
type acpPrompt struct {
	message *rpcMessage
	text    string
}

func (a *acp) command(*Environment) []string { return []string{"acp"} }

func (a *acp) open(ctx context.Context, resume string) (string, error) {
	var hello struct {
		ProtocolVersion   int
		AgentCapabilities struct {
			PromptCapabilities struct{ Image bool }
			Meta               struct {
				Antigravity struct{ SystemPrompt struct{ Append bool } }
			} `json:"_meta"`
		}
	}
	if err := a.ask(ctx, "initialize", acpHello, &hello); err != nil {
		return "", acpRefusal(err)
	}
	if hello.ProtocolVersion != 1 {
		return "", fail(ProtocolError, fmt.Sprintf("Antigravity speaks version %d of the protocol, and Kami version 1", hello.ProtocolVersion), nil)
	}
	o := a.session.options
	params := object{"cwd": o.Workspace, "mcpServers": a.servers()}
	appends := hello.AgentCapabilities.Meta.Antigravity.SystemPrompt.Append
	if o.Context != "" && appends {
		params["_meta"] = object{"antigravity": object{"systemPrompt": object{"append": o.Context}}}
	}
	a.session.mu.Lock()
	a.images = hello.AgentCapabilities.PromptCapabilities.Image
	if resume == "" && !appends {
		a.preface = o.Context // The protocol itself has no place for it.
	}
	a.loading = &acpReplay{session: resume}
	a.session.mu.Unlock()
	method := "session/new"
	if resume != "" {
		method, params["sessionId"] = "session/load", resume
	}
	var session acpSession
	if err := a.ask(ctx, method, params, &session); err != nil {
		return "", acpRefusal(err)
	}
	if resume != "" {
		session.SessionID = resume
	}
	if session.SessionID == "" {
		return "", fail(ProtocolError, "Antigravity did not name the conversation", nil)
	}
	a.session.mu.Lock()
	a.id, a.record, a.loading = session.SessionID, a.loading.turns, nil
	a.session.mu.Unlock()
	if err := a.choose(ctx, &session, "model", o.Model); err != nil {
		return "", err
	}
	return session.SessionID, a.choose(ctx, &session, "thought_level", o.Effort)
}

// servers offers Kami's tools.
func (a *acp) servers() []object {
	o := a.session.options
	servers := []object{}
	if o.Tools.Command != "" {
		variables := []object{}
		for _, entry := range o.Tools.Variables {
			name, value, _ := strings.Cut(entry, "=")
			variables = append(variables, object{"name": name, "value": value})
		}
		servers = append(servers, object{"name": "kami", "command": o.Tools.Command, "args": append([]string{}, o.Tools.Arguments...), "env": variables})
	}
	return servers
}

// choose sets the model or the effort. The answer has the options as they are then.
func (a *acp) choose(ctx context.Context, session *acpSession, category, value string) error {
	option := session.option(category)
	if value == "" || option.CurrentValue == value {
		return nil
	}
	if option.ID == "" {
		option.ID = category
	}
	err := a.ask(ctx, "session/set_config_option", object{"sessionId": session.SessionID, "configId": option.ID, "value": value}, session)
	var refusal *rpcError
	switch {
	case !errors.As(err, &refusal):
		return err
	case category == "model":
		return fail(ModelUnavailable, refusal.Message, refusal)
	}
	// The work can be done with the usual effort.
	a.session.mu.Lock()
	a.note(refusal.Message)
	a.session.mu.Unlock()
	return nil
}

func acpRefusal(err error) error {
	var refusal *rpcError
	if !errors.As(err, &refusal) {
		return err
	}
	code := ExecutionFailed
	switch refusal.Code {
	case -32000:
		code = SignInNeeded
	case -32002:
		code = SessionMissing
	case -32601, -32602:
		code = ProtocolError
	}
	return fail(code, refusal.Message, refusal)
}

// pump sends one message at a time, and the next when that one is proven.
func (a *acp) pump() {
	if a.stopping || a.refused || a.seeking {
		return
	}
	for _, m := range a.waiting {
		if m.sent {
			return
		}
	}
	if len(a.waiting) == 0 {
		return
	}
	m := a.waiting[0]
	m.sent = true
	prompt := &acpPrompt{message: m}
	blocks := a.blocks(m.Message, &prompt.text)
	a.prompts = append(a.prompts, prompt)
	a.call("session/prompt", object{"sessionId": a.id, "prompt": blocks}, func(result json.RawMessage, refusal *rpcError) { a.answered(prompt, result, refusal) })
}

func (a *acp) blocks(m Message, text *string) []object {
	files, images := slices.Clone(m.Files), []object{}
	for _, path := range m.Images {
		data, err := os.ReadFile(path)
		kind := http.DetectContentType(data)
		if err != nil || !a.images || len(data) > largestImage || !strings.HasPrefix(kind, "image/") {
			files = append(files, path) // It can look at the file itself.
			continue
		}
		images = append(images, object{"type": "image", "mimeType": kind, "data": base64.StdEncoding.EncodeToString(data)})
	}
	*text = withFiles(m.Text, files)
	if a.preface != "" {
		*text, a.preface = a.preface+"\n\n"+*text, ""
	}
	if strings.HasPrefix(strings.TrimSpace(*text), "/") {
		// It is a message, not a command. agy looks past spaces for one.
		*text = "Message:\n" + *text
	}
	blocks := []object{}
	if strings.TrimSpace(*text) != "" {
		blocks = append(blocks, object{"type": "text", "text": *text})
	}
	return append(blocks, images...)
}

// interrupt asks for the end again and again, because agy ignores it if it has not yet
// begun with the prompt. It does no harm to one that has ended.
func (a *acp) interrupt() {
	if a.stopping = len(a.prompts) > 0; !a.stopping {
		return
	}
	a.notify("session/cancel", object{"sessionId": a.id})
	time.AfterFunc(500*time.Millisecond, func() {
		a.session.mu.Lock()
		defer a.session.mu.Unlock()
		if a.stopping && !a.ended {
			a.interrupt()
		}
	})
}

// accept proves a message, and starts its turn if none is running.
func (a *acp) accept(prompt *acpPrompt) {
	m := prompt.message
	if a.find(m.ID) != m {
		return
	}
	if a.turn == nil {
		a.begin(m.ID)
		a.record = append(a.record, Turn{ID: m.ID})
	}
	turn := &a.record[len(a.record)-1]
	turn.Messages = append(turn.Messages, HistoryMessage{ID: m.ID, Text: prompt.text})
	a.prove(m, a.turn.id)
}

func (a *acp) answered(prompt *acpPrompt, data json.RawMessage, refusal *rpcError) {
	a.refused = false
	a.prompts = slices.DeleteFunc(a.prompts, func(other *acpPrompt) bool { return other == prompt })
	var result struct {
		StopReason string
		Usage      *struct{ InputTokens, OutputTokens, ThoughtTokens, CachedReadTokens, CachedWriteTokens int64 }
	}
	var failure error
	if refusal != nil {
		failure = acpRefusal(refusal)
	} else if !a.take(data, &result) || result.StopReason == "" {
		failure = fail(ProtocolError, "Antigravity ended a request in a way that Kami could not read: "+a.session.secrets.shortened(string(data)), nil)
	}
	unproven := a.find(prompt.message.ID) == prompt.message
	cancelled := result.StopReason == "cancelled"
	switch {
	case unproven && failure != nil && len(a.prompts) > 0:
		// agy takes no second prompt while a permission is open or the turn is being
		// cancelled. The next line from it is a reason to try again.
		if prompt.message.interrupted {
			a.refuse(prompt.message, nil)
			return
		}
		prompt.message.sent, a.refused = false, true
		return
	case unproven && failure != nil:
		a.stopping = false
		if a.turn != nil {
			a.refuse(prompt.message, failure)
			a.close("", failure)
			return
		}
		a.reject(prompt.message, failure)
		return
	case unproven && !cancelled:
		a.accept(prompt)
	}
	if usage := result.Usage; usage != nil && a.turn != nil {
		if a.turn.usage == nil {
			a.turn.usage = &Usage{}
		}
		a.turn.usage.Input += usage.InputTokens + usage.CachedWriteTokens
		a.turn.usage.CachedInput += usage.CachedReadTokens
		a.turn.usage.Output += usage.OutputTokens + usage.ThoughtTokens
	}
	if unproven && cancelled {
		a.unsure = prompt
	}
	if len(a.prompts) > 0 {
		if !cancelled {
			// The next message has taken its place in the turn.
			a.accept(a.prompts[0])
		}
		return
	}
	a.stopping = false
	if prompt := a.unsure; prompt != nil {
		a.unsure = nil
		a.seek(prompt, result.StopReason)
		return
	}
	if a.turn != nil {
		a.close(result.StopReason, failure)
	}
}

// seek looks in agy's record for a message that was cancelled before it had an effect.
// It is mostly there, and then it must not be sent again.
func (a *acp) seek(prompt *acpPrompt, reason string) {
	a.seeking = true
	a.loading = &acpReplay{session: a.id}
	a.call("session/load", object{"sessionId": a.id, "cwd": a.session.options.Workspace, "mcpServers": a.servers()}, func(_ json.RawMessage, refusal *rpcError) {
		replayed := a.loading.turns
		a.seeking, a.loading = false, nil
		switch {
		case refusal == nil && countText(replayed, prompt.text) > countText(a.record, prompt.text):
			a.accept(prompt)
		default:
			a.refuse(prompt.message, nil)
		}
		if a.turn != nil {
			a.close(reason, nil)
		}
	})
}

func countText(turns []Turn, text string) int {
	count := 0
	for _, turn := range turns {
		for _, message := range turn.Messages {
			if message.Text == text {
				count++
			}
		}
	}
	return count
}

// close ends the turn for the reason that agy gave.
func (a *acp) close(reason string, failure error) {
	a.said()
	outcome := Completed
	switch {
	case failure != nil:
		outcome = Failed
	case reason == "cancelled":
		outcome = Cancelled
	case a.complaint != "":
		outcome, failure = Failed, fail(complaintCode(a.complaint), a.complaint, nil)
	case reason != "end_turn":
		outcome, failure = Failed, fail(ExecutionFailed, "Antigravity ended the turn early: "+reason, nil)
	}
	a.complaint = ""
	a.record[len(a.record)-1].Outcome = outcome
	a.finish(outcome, failure)
}

func (a *acp) history(context.Context) ([]Turn, error) {
	a.session.mu.Lock()
	defer a.session.mu.Unlock()
	turns := slices.Clone(a.record)
	for at := range turns {
		turns[at].Messages = slices.Clone(turns[at].Messages)
	}
	return turns, nil
}

// asked allows what agy wants to do. Kami's sandbox is around the whole process, and
// what cannot be undone in an account goes through Kami's own tools.
func (a *acp) asked(method string, params json.RawMessage) (any, bool) {
	var request struct {
		Options []struct{ OptionID, Kind string }
	}
	if method != "session/request_permission" || !a.take(params, &request) {
		return nil, false
	}
	for _, option := range request.Options {
		if strings.HasPrefix(option.Kind, "allow") && !a.stopping {
			return object{"outcome": object{"outcome": "selected", "optionId": option.OptionID}}, true
		}
	}
	return object{"outcome": object{"outcome": "cancelled"}}, true
}
