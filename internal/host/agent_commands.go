package host

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"sync"

	"kami/enginebridge"
	"kami/harness/agentpreset"
	"kami/harness/tools"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/cliagents/tasks"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/httpapi"
	"kami/internal/kamitools"
)

// `kami agents` works in the shell of a chat and in that of an agent. The value in
// KAMI_SESSION says whose shell it is, and what it may do follows from that. Like the tools,
// it can only ask for the removal of an account in a chat; there is no command for it.

// chatShells knows the owner's chats by the value that their shells have.
type chatShells struct {
	mu    sync.Mutex
	chats map[string]*chatShell // by the chat's id
}

type chatShell struct {
	token     string
	desk      *taskDesk // nil until the chat can use agents
	selection func(context.Context) (agentpreset.Selection, error)
	jobs      tasks.Approval // of the turns that left background commands
}

func (s *chatShells) of(chat string) *chatShell {
	if s.chats == nil {
		s.chats = map[string]*chatShell{}
	}
	if s.chats[chat] == nil {
		s.chats[chat] = &chatShell{token: rand.Text()}
	}
	return s.chats[chat]
}

// environment is what the shell of a chat needs for the command.
func (s *chatShells) environment(chat, socket string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return []string{kamitools.SessionEnv + "=" + s.of(chat).token, "KAMI_SOCKET=" + socket}
}

// open lets a chat use the command with the tools that its preset allows.
func (s *chatShells) open(chat string, desk taskDesk, selection func(context.Context) (agentpreset.Selection, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	shell := s.of(chat)
	shell.desk, shell.selection = &desk, selection
}

// leaves keeps what the duties behind a turn ask for when it starts a background command.
// That command can go on after the turn, and nothing in its call says where it is from.
func (s *chatShells) leaves(chat string, approval tasks.Approval) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.of(chat).jobs.Add(approval)
}

func (s *chatShells) deleted(chat string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.chats, chat)
}

func (s *chatShells) desk(chat string) (taskDesk, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if shell := s.chats[chat]; shell != nil && shell.desk != nil {
		return *shell.desk, true
	}
	return taskDesk{}, false
}

// caller returns what the shell of a chat may do.
func (s *chatShells) caller(token string) (agentCaller, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, shell := range s.chats {
		if shell.token != token || shell.desk == nil {
			continue
		}
		desk, asks, jobs := *shell.desk, shell.desk.approval, shell.jobs
		jobs.Duties = slices.Clone(jobs.Duties)
		desk.approval = func(ctx context.Context) tasks.Approval {
			approval := jobs
			if asks != nil {
				approval.Add(asks(ctx))
			}
			return approval
		}
		return agentCaller{desk: desk, selection: shell.selection, start: desk.Start, session: func(folder string) cliagents.Session {
			// The shell of a chat reaches the socket only with full access, so its folder
			// is as good as any that the chat could name for a task.
			return cliagents.Session{Workspace: folder, AlsoWrite: []string{desk.workspace}}
		}}, true
	}
	return agentCaller{}, false
}

// agentCaller is somebody who uses `kami agents`.
type agentCaller struct {
	desk      taskDesk
	selection func(context.Context) (agentpreset.Selection, error) // nil allows all
	start     func(context.Context, tools.AgentTask) (any, error)
	session   func(folder string) cliagents.Session // the bounds of a CLI run by hand
}

var _ kamitools.AgentCommands = agentCaller{}

// commandTools are the tools that do the same. Where the owner has turned one off, its
// command is off too.
var commandTools = map[string]string{
	"status": "agents_status", "add": "agent_account", "code": "agent_account", "run": "subagent", "shell": "subagent",
	"send": "send_message", "read": "read_agent", "stop": "interrupt_agent", "update": "agent_cli",
}

func (c agentCaller) allowed(ctx context.Context, command string) error {
	tool := commandTools[command]
	if tool == "" {
		return fmt.Errorf("there is no command %q", command)
	}
	if c.selection == nil {
		return nil
	}
	selection, err := c.selection(ctx)
	if err == nil && !selection.Allows(tool, agentpreset.BuiltinToolSource(tool)) {
		err = fmt.Errorf("%s is turned off here", tool)
	}
	return err
}

func (c agentCaller) Do(ctx context.Context, command string, arguments json.RawMessage) (any, error) {
	if err := c.allowed(ctx, command); err != nil {
		return nil, err
	}
	var in struct {
		tools.AgentTask
		Name       string `json:"name"`
		Note       string `json:"note"`
		SignIn     string `json:"sign_in"`
		Code       string `json:"code"`
		Task       string `json:"task"`
		Message    string `json:"message"`
		QuestionID string `json:"question_id"`
	}
	if err := json.Unmarshal(arguments, &in); err != nil {
		return nil, err
	}
	switch command {
	case "status":
		return c.desk.Status(ctx)
	case "add":
		return c.desk.ChangeAccount(ctx, tools.AgentAccountChange{Action: "add", Agent: in.Agent, Account: in.Account, Name: in.Name, Note: &in.Note})
	case "code":
		return c.desk.ChangeAccount(ctx, tools.AgentAccountChange{Action: "submit_code", SignIn: in.SignIn, Code: in.Code})
	case "run":
		return c.start(ctx, in.AgentTask)
	case "send":
		return c.desk.Send(ctx, in.Task, in.Message, in.QuestionID)
	case "read":
		return c.desk.Read(ctx, in.Task)
	case "stop":
		return c.desk.Interrupt(ctx, in.Task)
	case "update":
		return c.update(ctx, in.Agent)
	}
	return nil, fmt.Errorf("there is no command %q", command)
}

type updatedCLI struct {
	Agent   string `json:"agent"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// update looks for newer versions of one CLI, or of all that are installed.
func (c agentCaller) update(ctx context.Context, name string) (any, error) {
	host, err := c.desk.agents()
	if err != nil {
		return nil, err
	}
	installs, updated := host.Manager.Accounts.Installs, []updatedCLI{}
	if name != "" {
		version, err := installs.Update(ctx, cliagents.CLI(name))
		return append(updated, updatedCLI{Agent: name, Version: version}), err
	}
	all, err := installs.Overview()
	if err != nil {
		return nil, err
	}
	for _, program := range all {
		if program.Version == "" {
			continue
		}
		one := updatedCLI{Agent: string(program.ID)}
		if one.Version, err = installs.Update(ctx, program.ID); err != nil {
			one.Error = err.Error() // The others can still be updated.
		}
		updated = append(updated, one)
	}
	return updated, ctx.Err()
}

func (c agentCaller) Shell(ctx context.Context, r kamitools.ShellRequest, in io.Reader, out, errOut io.Writer) (int, error) {
	if err := c.allowed(ctx, "shell"); err != nil {
		return 0, err
	}
	host, err := c.desk.agents()
	if err != nil {
		return 0, err
	}
	if !filepath.IsAbs(r.Folder) || (r.Account == "") == (r.Default == "") {
		return 0, errors.New("name an account, or a CLI with --default")
	}
	accounts, session := host.Manager.Accounts, c.session(filepath.Clean(r.Folder))
	if r.Account != "" {
		session.Account, err = findAgentAccount(accounts, r.Account)
	} else {
		var picked cliagents.Picked
		picked, err = accounts.Pick(ctx, cliagents.Request{CLI: cliagents.CLI(r.Default), Channel: session.Channel != ""})
		session.Account = picked.Account
	}
	if err != nil {
		return 0, err
	}
	return accounts.Shell(ctx, session, filepath.Clean(r.Folder), driver.Streams{In: in, Out: out, Err: errOut}, r.Arguments...)
}

// workerCommands returns what an agent may do. Its tasks have the same folder and access as
// itself. It can direct them, and their results go to the chat that it works for.
func (h *hostCLIAgents) workerCommands(session cliagent.ToolSession, selection func(context.Context, cliagent.ToolSession) (agentpreset.Selection, error)) (agentCaller, error) {
	task, found := h.Tasks.Task(session.Session.Handle)
	if !found {
		return agentCaller{}, errors.New("this session belongs to no task")
	}
	options := session.Options
	if lead, _ := h.Tasks.Task(task.Lead); task.Lead != "" {
		session.Options.Parent = lead.Parent // A helper has the access of its orchestrator's chat.
	}
	caller := agentCaller{desk: taskDesk{host: func() *hostCLIAgents { return h }, chat: task.ID, workspace: task.Workspace,
		approval: func(context.Context) tasks.Approval { return task.Approval }}}
	if selection != nil {
		caller.selection = func(ctx context.Context) (agentpreset.Selection, error) { return selection(ctx, session) }
	}
	caller.session = func(string) cliagents.Session {
		s := cliagents.Session{Workspace: task.Workspace, AlsoWrite: options.AlsoWrite, Channel: options.Channel, ReadOnly: options.ReadOnly}
		for _, name := range slices.Sorted(maps.Keys(options.Environment)) {
			s.Variables = append(s.Variables, name+"="+options.Environment[name])
		}
		return s
	}
	caller.start = func(ctx context.Context, in tools.AgentTask) (any, error) {
		switch {
		case task.Lead != "":
			return nil, errors.New("a helper cannot start tasks; ask your orchestrator with send_message")
		case task.OneOff:
			return nil, errors.New("a step of a workflow cannot start tasks; the workflow divides the work")
		case in.CWD != "" && filepath.Clean(in.CWD) != task.Workspace:
			// The agent can put a link into its folder, so a folder in it can be anywhere.
			return nil, errors.New("a task that an agent starts works in the agent's own folder " + task.Workspace + "; name the subfolder in the prompt")
		}
		started, err := h.Tasks.Start(ctx, tasks.Start{Asker: task.ID, Parent: task.Parent, Place: tasks.Place{Topic: task.Place.Topic}, Channel: task.Channel, ReadOnly: task.ReadOnly,
			Workspace: task.Workspace, AlsoWrite: options.AlsoWrite, Environment: options.Environment, Approval: task.Approval, Job: in.Job, Description: in.Description, Prompt: in.Prompt,
			Agent: enginebridge.AgentChoice{CLI: in.Agent, Account: in.Account, Model: in.Model, Effort: in.Effort}, Worktree: in.Worktree})
		if err != nil {
			return nil, err
		}
		return startedView(started, nil), nil
	}
	return caller, nil
}

// commands finds out who uses `kami agents`.
func (h *hostCLIAgents) commands(ctx context.Context, token string, shells *chatShells, selection func(context.Context, cliagent.ToolSession) (agentpreset.Selection, error)) (kamitools.AgentCommands, error) {
	if shells != nil {
		if caller, found := shells.caller(token); found {
			return caller, nil
		}
	}
	session, err := h.Engine.ResolveToolSession(ctx, token)
	if err != nil {
		return nil, err
	}
	return h.workerCommands(session, selection)
}

// startTask is for the owner, who starts a task for one of their chats without Kami.
func (s *chatShells) startTask(ctx context.Context, service *tasks.Service, chat string, task tools.AgentTask) (tasks.Started, error) {
	desk, found := s.desk(chat)
	if !found {
		return tasks.Started{}, httpapi.ErrNoAgentChat
	}
	desk.approval = nil // It is the owner's word, whatever the chat is doing now.
	start, err := desk.start(ctx, task)
	if err != nil {
		return tasks.Started{}, err
	}
	start.Job = cmp.Or(start.Job, "General assistant")
	return desk.run(ctx, service, start)
}
