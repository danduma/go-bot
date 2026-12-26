package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"kami/harness/agent"
)

// AgentTask is work for a coding agent. What is empty in Agent, Account, Model and
// Effort is Kami's choice.
type AgentTask struct {
	Description         string   `json:"description"`
	Job                 string   `json:"job"`
	Prompt              string   `json:"prompt"`
	Agent               string   `json:"agent,omitempty"`
	Account             string   `json:"account,omitempty"`
	Model               string   `json:"model,omitempty"`
	Effort              string   `json:"effort,omitempty"`
	CWD                 string   `json:"cwd,omitempty"`
	AlsoWrite           []string `json:"also_write,omitempty"`
	Worktree            bool     `json:"worktree,omitempty"`
	IncludeConversation bool     `json:"include_conversation,omitempty"`
}

type AgentAccountChange struct {
	Action  string   `json:"action"`
	Account string   `json:"account,omitempty"`
	Agent   string   `json:"agent,omitempty"`
	Name    string   `json:"name,omitempty"`
	Note    *string  `json:"note,omitempty"`
	SignIn  string   `json:"sign_in,omitempty"`
	Code    string   `json:"code,omitempty"`
	Order   []string `json:"order,omitempty"`
}

// AgentDesk runs the coding agents for one chat. The Host binds the chat, so no
// argument of the model names it. What a method returns is given to the model as JSON.
type AgentDesk interface {
	Status(ctx context.Context) (any, error)
	Start(ctx context.Context, task AgentTask) (any, error)
	Send(ctx context.Context, id, message, questionID string) (any, error)
	Interrupt(ctx context.Context, id string) (any, error)
	List(ctx context.Context) (any, error)
	Read(ctx context.Context, id string) (any, error)
	ChangeAccount(ctx context.Context, change AgentAccountChange) (any, error)
	ChangeCLI(ctx context.Context, action, cli string) (any, error)
}

const (
	maxTaskPrompt = 100_000
	maxTaskLabel  = 120
)

const agentNames = `"codex","claude","agy","opencode"`

// agentTool is one of the tools: its arguments are checked first, then the desk works.
type agentTool struct {
	desk AgentDesk
	spec agent.ToolSpec
	call func(raw json.RawMessage) (run func(context.Context, AgentDesk) (any, error), err error)
}

func (t agentTool) Spec() agent.ToolSpec { return t.spec }

func (t agentTool) Validate(raw json.RawMessage) error {
	_, err := t.call(raw)
	return err
}

func (t agentTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	run, err := t.call(raw)
	if err != nil {
		return "", err
	}
	result, err := run(ctx, t.desk)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(result)
	return string(data), err
}

// AgentTools are the tools with which a chat has work done by coding agents. jobs are those
// that have a designed bot.
func AgentTools(desk AgentDesk, jobs []string) []agent.Tool {
	tool := func(name, description, parameters string, parallel bool, call func(json.RawMessage) (func(context.Context, AgentDesk) (any, error), error)) agent.Tool {
		return agentTool{desk: desk, call: call, spec: agent.ToolSpec{Name: name, Description: description, Parameters: json.RawMessage(parameters), ParallelSafe: parallel}}
	}
	return []agent.Tool{
		tool("agents_status", "Show the coding agents: installed versions, accounts with their notes, models and efforts, what is left of each quota and when it resets, and the running tasks of this chat.",
			`{"type":"object","additionalProperties":false,"properties":{}}`, true, callStatus),
		tool("subagent", "Give a self-contained task to a coding agent (Codex, Claude Code, Antigravity or OpenCode) that works on its own in this computer. It returns an id at once and works on after your turn ends; its questions and its result arrive as messages, so do not wait or poll. Several tasks can run side by side. The agent does not see this conversation: put all it needs into prompt, or set include_conversation. Leave agent, account, model and effort out unless the owner asked for one or the task needs it; Kami then takes the first that can work.",
			subagentParameters(jobs), true, callStart),
		tool("send_message", "Send a message to a task of this chat. A working agent gets it during its turn; one that has finished or waits goes on in the same conversation. To answer a question, include its question_id. This confirms delivery, not the agent's answer.",
			`{"type":"object","additionalProperties":false,"required":["agent_id","message"],"properties":{"agent_id":{"type":"string"},"message":{"type":"string"},"question_id":{"type":"string"}}}`, false, callSend),
		tool("interrupt_agent", "Stop what a task of this chat is doing. It keeps its conversation, so send_message can continue it later.",
			`{"type":"object","additionalProperties":false,"required":["agent_id"],"properties":{"agent_id":{"type":"string"}}}`, false, callInterrupt),
		tool("list_agents", "List the tasks of this chat with agent, account, model, state, current step and time running. Results arrive as messages, so there is no need to poll.",
			`{"type":"object","additionalProperties":false,"properties":{}}`, true, callList),
		tool("read_agent", "Read a task of this chat: its progress, last messages, changed files and complete final result.",
			`{"type":"object","additionalProperties":false,"required":["agent_id"],"properties":{"agent_id":{"type":"string"}}}`, true, callRead),
		tool("agent_account", "Manage the accounts of the coding agents. add starts a sign-in for an agent and returns a link and possibly a code to type there; give both to the owner. If needs_code is true, the page gives a code back: pass it on with submit_code. cancel ends a sign-in. rename, note (when to use the account), enable and disable change one account. reorder takes all account ids, first choice first. remove asks the owner to confirm. Never ask for a password.",
			`{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["add","submit_code","cancel","rename","note","reorder","enable","disable","remove"]},"agent":{"type":"string","enum":[`+agentNames+`],"description":"add: whose account"},"account":{"type":"string","description":"Account id. With add: sign this account in again."},"name":{"type":"string","description":"add or rename"},"note":{"type":"string","description":"add or note; empty removes it"},"sign_in":{"type":"string","description":"submit_code or cancel: the id that add returned"},"code":{"type":"string","description":"submit_code"},"order":{"type":"array","items":{"type":"string"},"description":"reorder"}}}`, false, callAccount),
		tool("agent_cli", "Manage the programs of the coding agents. They update by themselves. install installs one now, check_updates looks for a newer version now, and previous_version goes back when a new version does not work.",
			`{"type":"object","additionalProperties":false,"required":["action","agent"],"properties":{"action":{"type":"string","enum":["install","check_updates","previous_version"]},"agent":{"type":"string","enum":[`+agentNames+`]}}}`, false, callCLI),
	}
}

func subagentParameters(designed []string) string {
	jobs := "What the agent's bot is called, which also decides its look. Prefer one of: " + strings.Join(designed, ", ") + ". Otherwise a short title of your own."
	text := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	schema, _ := json.Marshal(map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"description", "job", "prompt"},
		"properties": map[string]any{
			"description":          text("A few words that name the task for the owner"),
			"job":                  text(jobs),
			"prompt":               text("The whole task: goal, facts, files, limits and what to report"),
			"agent":                map[string]any{"type": "string", "enum": []string{"codex", "claude", "agy", "opencode"}},
			"account":              text("Id or name of an account"),
			"model":                text("A model that agents_status lists"),
			"effort":               text("An effort that agents_status lists for the model"),
			"cwd":                  text("Working folder; without it, this chat's folder"),
			"also_write":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "More folders that the agent may change. It can change only cwd otherwise."},
			"worktree":             map[string]any{"type": "boolean", "description": "Work in a new Git worktree and branch, so that parallel tasks in one repository do not disturb each other"},
			"include_conversation": map[string]any{"type": "boolean", "description": "Also give the agent this conversation as a file"},
		},
	})
	return string(schema)
}

func callStatus(raw json.RawMessage) (func(context.Context, AgentDesk) (any, error), error) {
	var none struct{}
	if err := decodeStrictToolObject(raw, &none); err != nil {
		return nil, err
	}
	return func(ctx context.Context, d AgentDesk) (any, error) { return d.Status(ctx) }, nil
}

func callStart(raw json.RawMessage) (func(context.Context, AgentDesk) (any, error), error) {
	var task AgentTask
	if err := decodeStrictToolObject(raw, &task); err != nil {
		return nil, err
	}
	task.Description, task.Job = strings.TrimSpace(task.Description), strings.TrimSpace(task.Job)
	switch {
	case task.Description == "" || strings.TrimSpace(task.Prompt) == "":
		return nil, errors.New("description and prompt are required")
	case task.Job == "":
		return nil, errors.New("job is required: one of the listed jobs or a short title")
	case utf8.RuneCountInString(task.Description) > maxTaskLabel || utf8.RuneCountInString(task.Job) > maxTaskLabel:
		return nil, errors.New("description and job can have at most 120 characters")
	case len(task.Prompt) > maxTaskPrompt:
		return nil, errors.New("prompt is too long; put the material in a file and name it")
	}
	return func(ctx context.Context, d AgentDesk) (any, error) { return d.Start(ctx, task) }, nil
}

type agentTarget struct {
	AgentID    string `json:"agent_id"`
	Message    string `json:"message"`
	QuestionID string `json:"question_id"`
}

func callSend(raw json.RawMessage) (func(context.Context, AgentDesk) (any, error), error) {
	var to agentTarget
	if err := decodeStrictToolObject(raw, &to); err != nil {
		return nil, err
	}
	if to.AgentID == "" || strings.TrimSpace(to.Message) == "" {
		return nil, errors.New("agent_id and message are required")
	}
	if len(to.Message) > maxTaskPrompt {
		return nil, errors.New("message is too long; put the material in a file and name it")
	}
	return func(ctx context.Context, d AgentDesk) (any, error) {
		return d.Send(ctx, to.AgentID, to.Message, to.QuestionID)
	}, nil
}

func targetOnly(raw json.RawMessage) (string, error) {
	var to struct {
		AgentID string `json:"agent_id"`
	}
	if err := decodeStrictToolObject(raw, &to); err != nil {
		return "", err
	}
	if to.AgentID == "" {
		return "", errors.New("agent_id is required")
	}
	return to.AgentID, nil
}

func callInterrupt(raw json.RawMessage) (func(context.Context, AgentDesk) (any, error), error) {
	id, err := targetOnly(raw)
	return func(ctx context.Context, d AgentDesk) (any, error) { return d.Interrupt(ctx, id) }, err
}

func callRead(raw json.RawMessage) (func(context.Context, AgentDesk) (any, error), error) {
	id, err := targetOnly(raw)
	return func(ctx context.Context, d AgentDesk) (any, error) { return d.Read(ctx, id) }, err
}

func callAccount(raw json.RawMessage) (func(context.Context, AgentDesk) (any, error), error) {
	var change AgentAccountChange
	if err := decodeStrictToolObject(raw, &change); err != nil {
		return nil, err
	}
	need := func(present bool, what string) error {
		if present {
			return nil
		}
		return errors.New(change.Action + " needs " + what)
	}
	var err error
	switch change.Action {
	case "add":
		err = need(change.Agent != "" || change.Account != "", "agent")
	case "submit_code":
		err = need(change.SignIn != "" && strings.TrimSpace(change.Code) != "", "sign_in and code")
	case "cancel":
		err = need(change.SignIn != "", "sign_in")
	case "rename":
		err = need(change.Account != "" && strings.TrimSpace(change.Name) != "", "account and name")
	case "note":
		err = need(change.Account != "" && change.Note != nil, "account and note")
	case "reorder":
		err = need(len(change.Order) > 0, "order")
	case "enable", "disable", "remove":
		err = need(change.Account != "", "account")
	default:
		err = errors.New("unknown action")
	}
	return func(ctx context.Context, d AgentDesk) (any, error) { return d.ChangeAccount(ctx, change) }, err
}

func callCLI(raw json.RawMessage) (func(context.Context, AgentDesk) (any, error), error) {
	var args struct {
		Action string `json:"action"`
		Agent  string `json:"agent"`
	}
	if err := decodeStrictToolObject(raw, &args); err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"install", "check_updates", "previous_version"}, args.Action) || args.Agent == "" {
		return nil, errors.New("action and agent are required")
	}
	return func(ctx context.Context, d AgentDesk) (any, error) { return d.ChangeCLI(ctx, args.Action, args.Agent) }, nil
}

func callList(raw json.RawMessage) (func(context.Context, AgentDesk) (any, error), error) {
	var none struct{}
	if err := decodeStrictToolObject(raw, &none); err != nil {
		return nil, err
	}
	return func(ctx context.Context, d AgentDesk) (any, error) { return d.List(ctx) }, nil
}
