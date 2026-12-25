package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"kami/enginebridge"
	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/clock"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/harness/tools"
	"kami/internal/approvals"
	"kami/internal/apps"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/cliagents/tasks"
)

// signInWait is how long a tool call waits for the link of a sign-in. It is real time,
// because a CLI has to start and ask its vendor.
const signInWait = 45 * time.Second

var errNoAgents = errors.New("the coding agents are unavailable; the Host log says why")

// taskDesk runs the coding agents for one chat.
type taskDesk struct {
	host      func() *hostCLIAgents
	chat      string
	workspace string
	topic     func() string // the slug of the chat's topic, or ""
	apps      *apps.Store
	// conversation returns the events of the chat, and cuts what was forgotten in it.
	conversation func() ([]sessionformat.Event, error)
	cuts         func() *sessionformat.ForgottenCuts
	files        agent.NativeFilePathResolver
	approve      *approvals.Service
	origin       func() approvals.Origin
	// approval is what the duties behind the work under ctx ask for. May be nil.
	approval func(ctx context.Context) tasks.Approval
}

var _ tools.AgentDesk = taskDesk{}

// tools are those that the preset of the chat allows. LocalToolSource layers bypass
// assembly's own filter.
func (d taskDesk) tools(selection agentpreset.Selection) []agent.Tool {
	return slices.DeleteFunc(tools.AgentTools(d, tasks.Jobs), func(tool agent.Tool) bool {
		name := tool.Spec().Name
		return !selection.Allows(name, agentpreset.BuiltinToolSource(name))
	})
}

func (d taskDesk) agents() (*hostCLIAgents, error) {
	if host := d.host(); host != nil {
		return host, nil
	}
	return nil, errNoAgents
}

type agentAccountView struct {
	ID       string          `json:"id"`
	Agent    cliagents.CLI   `json:"agent"`
	Name     string          `json:"name"`
	Note     string          `json:"note,omitempty"`
	Enabled  bool            `json:"enabled"`
	SignedIn bool            `json:"signed_in"`
	Channels bool            `json:"for_channels,omitempty"`
	APIKeys  bool            `json:"uses_api_keys,omitempty"` // costs money for each use
	Quota    driver.Quota    `json:"quota"`
	Problem  string          `json:"problem,omitempty"`
	Models   []agentModel    `json:"models,omitempty"`
	SignIn   *agentSignInTip `json:"sign_in,omitempty"`
}

type agentModel struct {
	ID      string   `json:"id"`
	Efforts []string `json:"efforts,omitempty"`
	Default bool     `json:"default,omitempty"`
}

// agentSignInTip is a sign-in that the owner has to finish.
type agentSignInTip struct {
	ID        string                `json:"sign_in"`
	Account   string                `json:"account"`
	State     cliagents.SignInState `json:"state"`
	URL       string                `json:"url,omitempty"`
	UserCode  string                `json:"user_code,omitempty"`
	NeedsCode bool                  `json:"needs_code,omitempty"`
	Error     string                `json:"error,omitempty"`
	Next      string                `json:"next,omitempty"`
}

func signInTip(s cliagents.SignInAttempt) agentSignInTip {
	tip := agentSignInTip{ID: s.ID, Account: s.AccountID, State: s.State, URL: s.URL, UserCode: s.UserCode, NeedsCode: s.NeedsCode, Error: s.Error}
	switch s.State {
	case cliagents.WaitingForYou:
		tip.Next = "Give the owner the link."
		if s.UserCode != "" {
			tip.Next = "Give the owner the link and the code to type there."
		}
		if s.NeedsCode {
			tip.Next += " The page shows a code afterwards; pass it on with submit_code."
		}
	case cliagents.Installing, cliagents.Checking:
		tip.Next = "This is still going on; agents_status shows the link or the result."
	}
	return tip
}

func (d taskDesk) Status(ctx context.Context) (any, error) {
	host, err := d.agents()
	if err != nil {
		return nil, err
	}
	accounts, err := host.Manager.Accounts.Status()
	if err != nil {
		return nil, err
	}
	saved, err := host.Manager.Accounts.Installs.Store.Read()
	if err != nil {
		return nil, err
	}
	type program struct {
		Agent   cliagents.CLI `json:"agent"`
		Name    string        `json:"name"`
		Version string        `json:"version,omitempty"`
	}
	var out struct {
		Agents   []program          `json:"agents"`
		Accounts []agentAccountView `json:"accounts"`
		Tasks    []taskRow          `json:"tasks"`
	}
	for _, spec := range cliagents.Specs() {
		out.Agents = append(out.Agents, program{spec.ID, spec.Name, saved.Installed[spec.ID].Version})
	}
	out.Accounts = []agentAccountView{}
	for _, s := range accounts {
		view := agentAccountView{ID: s.Account.ID, Agent: s.Account.CLI, Name: s.Account.Name, Note: s.Account.Note, Enabled: s.Account.Enabled,
			SignedIn: s.SignedIn, Channels: s.Account.ForChannels, APIKeys: s.Account.Source == cliagents.KamiSettings, Quota: s.Quota, Problem: s.QuotaError}
		for _, model := range s.Models {
			view.Models = append(view.Models, agentModel{model.ID, model.Efforts, model.Default})
		}
		if s.SignIn != nil && s.SignIn.State != cliagents.SignInDone {
			tip := signInTip(*s.SignIn)
			view.SignIn = &tip
		}
		out.Accounts = append(out.Accounts, view)
	}
	out.Tasks, err = d.rows(ctx, host, true)
	return out, err
}

// taskRow is a task as the model sees it.
type taskRow struct {
	ID          string                     `json:"agent_id"`
	Description string                     `json:"description"`
	Job         string                     `json:"job"`
	State       string                     `json:"state"`
	Agent       *tasks.Agent               `json:"agent,omitempty"`
	Step        string                     `json:"step,omitempty"`
	Running     string                     `json:"running_for,omitempty"`
	Folder      string                     `json:"folder"`
	Branch      string                     `json:"branch,omitempty"`
	Background  int                        `json:"background_commands,omitempty"`
	Questions   []enginebridge.Interaction `json:"questions,omitempty"`
	Failure     *enginebridge.Error        `json:"failure,omitempty"`
	Helpers     []taskRow                  `json:"helpers,omitempty"` // report to this agent, not to the chat
}

func rowOf(s tasks.Status) taskRow {
	row := taskRow{ID: s.Task.ID, Description: s.Task.Description, Job: s.Task.Job, State: s.State, Agent: s.Agent, Step: s.Step,
		Folder: s.Task.Workspace, Background: s.Background, Questions: s.Questions, Failure: s.Failure}
	if s.Task.Worktree != nil {
		row.Branch = s.Task.Worktree.Branch
	}
	if active(s) && !s.Since.IsZero() {
		row.Running = clock.Now().Sub(s.Since).Round(time.Second).String()
	}
	for _, helper := range s.Helpers {
		row.Helpers = append(row.Helpers, rowOf(helper))
	}
	return row
}

func active(s tasks.Status) bool {
	return s.State == "queued" || s.State == "running" || s.State == "waiting"
}

func (d taskDesk) rows(ctx context.Context, host *hostCLIAgents, unfinished bool) ([]taskRow, error) {
	list, err := host.Tasks.List(ctx, d.chat)
	rows := []taskRow{}
	for _, status := range list {
		if !unfinished || active(status) {
			rows = append(rows, rowOf(status))
		}
	}
	return rows, err
}

func (d taskDesk) List(ctx context.Context) (any, error) {
	host, err := d.agents()
	if err != nil {
		return nil, err
	}
	return d.rows(ctx, host, false)
}

func (d taskDesk) Read(ctx context.Context, id string) (any, error) {
	host, err := d.agents()
	if err != nil {
		return nil, err
	}
	detail, err := host.Tasks.Read(ctx, d.chat, id)
	if err != nil {
		return nil, err
	}
	out := struct {
		taskRow
		Messages []string `json:"last_messages,omitempty"`
		Changed  []string `json:"changed_files,omitempty"`
		Problem  string   `json:"changed_files_problem,omitempty"`
		Result   string   `json:"result,omitempty"`
		// Talk is what the agents told each other. The user did not say it.
		Talk []tasks.Spoken `json:"messages_between_agents,omitempty"`
	}{taskRow: rowOf(detail.Status), Talk: detail.Talk, Messages: detail.Messages, Changed: detail.Changed, Problem: detail.ChangedError}
	if detail.Result != nil {
		var parts []string
		for _, block := range detail.Result.Content {
			parts = append(parts, block.Text)
		}
		out.Result = strings.Join(parts, "\n")
	}
	return out, nil
}

func (d taskDesk) Start(ctx context.Context, task tools.AgentTask) (any, error) {
	host, err := d.agents()
	if err != nil {
		return nil, err
	}
	start, err := d.start(ctx, task)
	if err != nil {
		return nil, err
	}
	started, err := host.Tasks.Start(ctx, start)
	if err != nil {
		return nil, err
	}
	return startedView(started), nil
}

func startedView(started tasks.Started) any {
	return struct {
		ID        string      `json:"agent_id"`
		Job       string      `json:"job"`
		Agent     tasks.Agent `json:"agent"`
		Folder    string      `json:"folder"`
		Branch    string      `json:"branch,omitempty"`
		Continued bool        `json:"continued,omitempty"`
		Note      string      `json:"note,omitempty"`
	}{started.Task.ID, started.Task.Job, started.Agent, started.Task.Workspace, rowOf(tasks.Status{Task: started.Task}).Branch, started.Continued, started.Note}
}

// start is a task with what the Host knows of the chat that asks.
func (d taskDesk) start(ctx context.Context, task tools.AgentTask) (tasks.Start, error) {
	start := tasks.Start{Asker: d.chat, Workspace: d.workspace, Job: task.Job, Description: task.Description, Prompt: task.Prompt,
		Agent: enginebridge.AgentChoice{CLI: task.Agent, Account: task.Account, Model: task.Model, Effort: task.Effort},
		CWD:   task.CWD, AlsoWrite: task.AlsoWrite, Worktree: task.Worktree, Approval: d.asks(ctx)}
	if d.topic != nil {
		start.Place.Topic = d.topic()
	}
	var err error
	if start.Place.App, err = d.appIn(ctx, task.CWD); err != nil {
		return start, err
	}
	if task.IncludeConversation {
		if start.Conversation, err = d.transcript(); err != nil {
			return start, fmt.Errorf("read this conversation for the agent: %w", err)
		}
	}
	return start, nil
}

func (d taskDesk) asks(ctx context.Context) tasks.Approval {
	if d.approval == nil {
		return tasks.Approval{}
	}
	return d.approval(ctx)
}

// appIn names the app whose project a folder is in. An app keeps one session.
func (d taskDesk) appIn(ctx context.Context, folder string) (string, error) {
	if d.apps == nil || folder == "" {
		return "", nil
	}
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(d.workspace, folder)
	}
	all, err := d.apps.List(ctx)
	if err != nil {
		return "", err
	}
	for _, app := range all {
		if inside, err := filepath.Rel(app.ProjectPath, folder); app.ProjectPath != "" && err == nil && filepath.IsLocal(inside) {
			return app.ID, nil
		}
	}
	return "", nil
}

// transcript is the conversation as the model sees it.
func (d taskDesk) transcript() (string, error) {
	if d.conversation == nil {
		return "", errors.New("this chat has no conversation to include")
	}
	events, err := d.conversation()
	if err != nil {
		return "", err
	}
	var cuts *sessionformat.ForgottenCuts
	if d.cuts != nil {
		cuts = d.cuts()
	}
	_, messages, err := agent.ProjectHistoryContext(events, cuts, d.files)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, message := range messages {
		who := map[string]string{"user": "User", "assistant": "Kami", "tool": "Result of " + message.ToolName}[message.Role]
		if who == "" {
			continue // Kami's own instructions are not part of the conversation.
		}
		if text := strings.TrimSpace(message.Content); text != "" {
			fmt.Fprintf(&out, "## %s\n\n%s\n\n", who, text)
		}
		for _, call := range message.ToolCalls {
			fmt.Fprintf(&out, "## Kami used %s\n\n%s\n\n", call.Name, call.Arguments)
		}
	}
	return out.String(), nil
}

func (d taskDesk) Send(ctx context.Context, id, message, question string) (any, error) {
	host, err := d.agents()
	if err != nil {
		return nil, err
	}
	if err := host.Tasks.Send(ctx, tasks.Message{Caller: d.chat, ID: id, Text: message, Question: question, Approval: d.asks(ctx)}); err != nil {
		return nil, err
	}
	return map[string]any{"delivered": true, "message": "The agent has the message. What comes of it arrives as a message."}, nil
}

func (d taskDesk) Interrupt(ctx context.Context, id string) (any, error) {
	host, err := d.agents()
	if err != nil {
		return nil, err
	}
	return map[string]any{"accepted": true}, host.Tasks.Stop(ctx, d.chat, id)
}

func (d taskDesk) ChangeCLI(ctx context.Context, action, name string) (any, error) {
	host, err := d.agents()
	if err != nil {
		return nil, err
	}
	installs, cli := host.Manager.Accounts.Installs, cliagents.CLI(name)
	if _, err := cliagents.SpecOf(cli); err != nil {
		return nil, err
	}
	var version string
	switch action {
	case "install":
		version, err = installs.Install(ctx, cli)
	case "check_updates":
		version, err = installs.Update(ctx, cli)
	case "previous_version":
		saved, readErr := installs.Store.Read()
		if readErr != nil {
			return nil, readErr
		}
		if version = saved.Installed[cli].Version; version == "" {
			return nil, fmt.Errorf("%s is not installed", name)
		}
		version, err = installs.Hold(cli, version)
	default:
		return nil, errors.New("unknown action")
	}
	if err != nil {
		return nil, err
	}
	return map[string]string{"agent": name, "version": version}, nil
}

func (d taskDesk) ChangeAccount(ctx context.Context, change tools.AgentAccountChange) (any, error) {
	host, err := d.agents()
	if err != nil {
		return nil, err
	}
	accounts := host.Manager.Accounts
	var account cliagents.Account
	if change.Account != "" {
		if account, err = findAgentAccount(accounts, change.Account); err != nil {
			return nil, err
		}
	}
	edit := cliagents.Edit{}
	switch change.Action {
	case "add":
		request := cliagents.SignInRequest{Account: account.ID}
		if account.ID == "" {
			request.CLI, request.Name = cliagents.CLI(change.Agent), change.Name
			if change.Note != nil {
				request.Note = *change.Note
			}
		}
		attempt, err := accounts.SignIn(request)
		if err != nil {
			return nil, err
		}
		return awaitSignIn(ctx, accounts, attempt, cliagents.Installing)
	case "submit_code":
		if err := accounts.GiveCode(change.SignIn, change.Code); err != nil {
			return nil, err
		}
		attempt, err := accounts.Attempt(change.SignIn)
		if err != nil {
			return nil, err
		}
		return awaitSignIn(ctx, accounts, attempt, cliagents.Checking)
	case "cancel":
		return map[string]bool{"cancelled": true}, accounts.CancelSignIn(change.SignIn)
	case "reorder":
		ids := make([]string, 0, len(change.Order))
		for _, name := range change.Order {
			account, err := findAgentAccount(accounts, name)
			if err != nil {
				return nil, err
			}
			ids = append(ids, account.ID)
		}
		return map[string][]string{"order": ids}, accounts.Reorder(ids)
	case "remove":
		return d.askToRemove(account)
	case "rename":
		edit.Name = &change.Name
	case "note":
		edit.Note = change.Note
	case "enable", "disable":
		on := change.Action == "enable"
		edit.Enabled = &on
	default:
		return nil, errors.New("unknown action")
	}
	account, err = accounts.Edit(account.ID, edit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"account": account.ID, "agent": account.CLI, "name": account.Name, "note": account.Note, "enabled": account.Enabled}, nil
}

// findAgentAccount takes an id or a name that only one account has.
func findAgentAccount(accounts *cliagents.Accounts, wanted string) (cliagents.Account, error) {
	all, err := accounts.Status()
	if err != nil {
		return cliagents.Account{}, err
	}
	var named []cliagents.Account
	for _, s := range all {
		if s.Account.ID == wanted {
			return s.Account, nil
		}
		if strings.EqualFold(s.Account.Name, wanted) {
			named = append(named, s.Account)
		}
	}
	switch len(named) {
	case 1:
		return named[0], nil
	case 0:
		return cliagents.Account{}, fmt.Errorf("there is no agent account %q; agents_status lists them", wanted)
	}
	return cliagents.Account{}, fmt.Errorf("several agent accounts are called %q; use the id", wanted)
}

// awaitSignIn waits a moment for a sign-in to leave a state, so that the answer has the
// link or the result. The sign-in goes on in any case.
func awaitSignIn(ctx context.Context, accounts *cliagents.Accounts, attempt cliagents.SignInAttempt, during cliagents.SignInState) (any, error) {
	end := time.NewTimer(signInWait)
	defer end.Stop()
	look := time.NewTicker(100 * time.Millisecond)
	defer look.Stop()
	for attempt.State == during {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-end.C:
			return signInTip(attempt), nil
		case <-look.C:
		}
		next, err := accounts.Attempt(attempt.ID)
		if err != nil {
			return nil, err
		}
		attempt = next
	}
	return signInTip(attempt), nil
}

const removeAgentAccountKind = "agent-account.remove"

// askToRemove lets the owner decide, because the CLI's conversations go with the account.
func (d taskDesk) askToRemove(account cliagents.Account) (any, error) {
	if account.Source != cliagents.SignedIn {
		return nil, cliagents.ErrOfSettings
	}
	if d.approve == nil {
		return nil, errors.New("approvals are unavailable")
	}
	spec, err := cliagents.SpecOf(account.CLI)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(account.ID)
	if err != nil {
		return nil, err
	}
	_, err = d.approve.Create(approvals.Draft{Kind: removeAgentAccountKind, Origin: d.origin(), Card: approvals.Card{
		Title:   fmt.Sprintf("Remove the %s account %q", spec.Name, account.Name),
		Detail:  "Kami signs it out and deletes its folder, with the conversations that " + spec.Name + " saved there. Tasks that use it now will fail.",
		Payload: payload,
	}})
	if err != nil {
		return nil, err
	}
	return map[string]string{"result": approvals.WaitText}, nil
}

// removeAgentAccount is what the owner allowed.
func removeAgentAccount(host func() *hostCLIAgents) approvals.Action {
	return func(ctx context.Context, r approvals.Request) (string, error) {
		var id string
		if err := json.Unmarshal(r.Payload, &id); err != nil {
			return "", errors.Join(approvals.ErrNotMade, err)
		}
		agents := host()
		if agents == nil {
			return "", errors.Join(approvals.ErrNotMade, errNoAgents)
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := agents.Manager.Accounts.Remove(ctx, id); err != nil {
			return "", err
		}
		return "The account was removed.", nil
	}
}

// maxTopicNotes is how much of a topic goes in front of a task.
const maxTopicNotes = 24 << 10

// topicNotes gives a task the notes and rules of the topic that it was asked for in.
func topicNotes(folder *memory.Folder) func(context.Context, tasks.Task) (string, error) {
	return func(_ context.Context, task tasks.Task) (string, error) {
		if task.Place.Topic == "" {
			return "", nil
		}
		notes, err := folder.Notes()
		if err != nil && len(notes) == 0 {
			return "", err
		}
		place := "topics/" + task.Place.Topic + "/"
		rank := func(n memory.Note) int { // What always holds in a topic comes first.
			return slices.Index([]string{place + "preferences.md", place + "topic.md"}, n.Path)
		}
		notes = slices.DeleteFunc(notes, func(n memory.Note) bool {
			return !strings.HasPrefix(n.Path, place) || n.Broken || n.State != "" && n.State != "active" || strings.TrimSpace(n.Body) == ""
		})
		slices.SortStableFunc(notes, func(a, b memory.Note) int { return rank(b) - rank(a) })
		var out strings.Builder
		var left []string
		for _, n := range notes {
			text := fmt.Sprintf("\n### %s (%s)\n\n%s\n", n.Title, n.Path, strings.TrimSpace(n.Body))
			if out.Len()+len(text) > maxTopicNotes {
				left = append(left, n.Path)
				continue
			}
			out.WriteString(text)
		}
		if len(left) > 0 {
			out.WriteString("\nMore notes, for the memory tool: " + strings.Join(left, ", ") + "\n")
		}
		if out.Len() == 0 {
			return "", nil
		}
		return "Notes and rules of the topic that this task belongs to:\n" + out.String(), nil
	}
}

// agentSections tells Kami whom it can give work. Exact quotas are in agents_status, so
// this text seldom changes.
func (h *hostCLIAgents) agentSections() []agent.RuntimeContextSection {
	if h == nil {
		return nil
	}
	accounts, err := h.Manager.Accounts.Status()
	if err != nil {
		return nil // The log has it from the loop that looks after the accounts.
	}
	text := cliagents.DescribeAgents(accounts, false, clock.Now())
	if text == "" {
		return nil
	}
	return []agent.RuntimeContextSection{{Name: "agents", Text: text, Source: "builtin:session-context"}}
}

// chatDeleted ends the tasks of a deleted chat. Repeating the deletion of the chat
// repeats what did not work.
func (h *hostCLIAgents) chatDeleted(chat string) error {
	if h == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	kept, err := h.Tasks.DeleteChat(ctx, chat)
	for _, worktree := range kept {
		slog.Info("kept the worktree of a deleted task, because its work is nowhere else", "path", worktree.Path, "branch", worktree.Branch)
	}
	return err
}
