package tasks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"kami/enginebridge"
	"kami/harness/agent"
	"kami/internal/cliagents"
)

// AgentTools are what an agent has to work with others. The caller is the id of its session,
// which the Host knows from the call; no argument can name another sender.
func (s *Service) AgentTools(caller string) []agent.Tool {
	task, there := s.Task(caller)
	if !there {
		return nil
	}
	tools := []agent.Tool{
		peerTool("list_peers", "List the other agents at work in your task, and those of other tasks in the same repository or folder: id, name, role, CLI, state, current step, folder, branch and changed files.",
			`{"type":"object","additionalProperties":false,"properties":{}}`,
			func(ctx context.Context, _ struct{}) (any, error) {
				list, err := s.Peers(ctx, caller)
				return map[string]any{"you": map[string]string{"id": task.ID, "name": task.called(), "role": task.role(), "task": task.team()}, "peers": list}, err
			}),
		peerTool("send_message", "Send a message to one agent of list_peers, only to coordinate the work. A busy agent gets it after its current turn, and an idle one wakes. The call returns at once; an answer arrives later as a message.",
			`{"type":"object","additionalProperties":false,"required":["to","message"],"properties":{"to":{"type":"string","description":"The id of the agent, or its name if it is in your task."},"message":{"type":"string","minLength":1}}}`,
			func(ctx context.Context, in struct {
				To      string `json:"to"`
				Message string `json:"message"`
			}) (any, error) {
				target, err := s.Tell(ctx, caller, in.To, in.Message)
				if err != nil {
					return nil, err
				}
				return map[string]any{"accepted": true, "to": target.ID, "name": target.called()}, nil
			}),
	}
	if task.Lead != "" || task.OneOff {
		return tools
	}
	type helper struct {
		Helper string `json:"helper"`
	}
	const which = `{"type":"object","additionalProperties":false,"required":["helper"],"properties":{"helper":{"type":"string","description":"Its id or name."}}}`
	return append(tools,
		peerTool("start_helper", "Start a helper, another CLI agent, for a part of your task that can run at the same time or needs another CLI. Give it a separate set of files. "+
			"It works in your folder, or in a Git worktree of its own. Its result arrives as a message, so do not wait or poll. Prefer one of these jobs: "+strings.Join(Jobs, ", ")+".",
			`{"type":"object","additionalProperties":false,"required":["name","job","prompt"],"properties":{"name":{"type":"string","minLength":1,"maxLength":120},"job":{"type":"string","maxLength":120},`+
				`"prompt":{"type":"string","minLength":1,"description":"The whole work, with the files that it may change. It does not see your conversation."},`+
				`"agent":{"type":"string","enum":[`+cliNames()+`]},"account":{"type":"string"},"model":{"type":"string"},"effort":{"type":"string"},"worktree":{"type":"boolean"}}}`,
			func(ctx context.Context, in struct {
				Name     string `json:"name"`
				Job      string `json:"job"`
				Prompt   string `json:"prompt"`
				Agent    string `json:"agent"`
				Account  string `json:"account"`
				Model    string `json:"model"`
				Effort   string `json:"effort"`
				Worktree bool   `json:"worktree"`
			}) (any, error) {
				started, err := s.StartHelper(ctx, caller, HelperStart{Name: in.Name, Job: in.Job, Prompt: in.Prompt, Worktree: in.Worktree,
					Agent: enginebridge.AgentChoice{CLI: in.Agent, Account: in.Account, Model: in.Model, Effort: in.Effort}})
				if err != nil {
					return nil, err
				}
				out := map[string]any{"id": started.Task.ID, "name": started.Task.Name, "job": started.Task.Job, "agent": started.Agent, "folder": started.Task.Workspace}
				if started.Task.Worktree != nil {
					out["branch"] = started.Task.Worktree.Branch
				}
				return out, nil
			}),
		peerTool("read_agent", "Read the progress of one of your helpers: state, last messages, changed files and whole result.", which,
			func(ctx context.Context, in helper) (any, error) { return s.ReadHelper(ctx, caller, in.Helper) }),
		peerTool("stop_helper", "Stop one of your helpers. While your task is open, send_message makes it go on.", which,
			func(ctx context.Context, in helper) (any, error) {
				task, err := s.StopHelper(ctx, caller, in.Helper)
				return map[string]any{"stopped": err == nil, "id": task.ID}, err
			}))
}

func cliNames() string {
	var names []string
	for _, spec := range cliagents.Specs() {
		names = append(names, `"`+string(spec.ID)+`"`)
	}
	return strings.Join(names, ",")
}

// tool decodes its arguments strictly, so that a made-up field such as a sender is refused.
type tool[In any] struct {
	spec agent.ToolSpec
	run  func(context.Context, In) (any, error)
}

func peerTool[In any](name, description, parameters string, run func(context.Context, In) (any, error)) agent.Tool {
	return tool[In]{agent.ToolSpec{Name: name, Description: description, Parameters: json.RawMessage(parameters)}, run}
}

func (t tool[In]) Spec() agent.ToolSpec { return t.spec }

func (t tool[In]) decode(raw json.RawMessage) (in In, err error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		return in, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return in, errors.New("expected one object")
	}
	return in, nil
}

func (t tool[In]) Validate(raw json.RawMessage) error {
	_, err := t.decode(raw)
	return err
}

func (t tool[In]) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	in, err := t.decode(raw)
	if err != nil {
		return "", err
	}
	value, err := t.run(ctx, in)
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(value)
	return string(out), err
}
