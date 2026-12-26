package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kami/enginebridge"
	"kami/harness/tools"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/cliagents/tasks"
	"kami/internal/hostruntime"
)

// AgentsPath is where the owner manages the coding agents and their tasks.
const AgentsPath = "/v1/agents"

// installWait is how long a request waits for an installation, which goes on without it.
// It is real time, because a program is downloaded.
const installWait = 20 * time.Second

// AgentsOptions are what the routes of the agents need from the Host.
type AgentsOptions struct {
	Accounts *cliagents.Accounts
	Tasks    *tasks.Service
	// Start begins a task for a chat, or for the main chat if that is empty. It returns
	// ErrNoAgentChat for a chat that is not the owner's or not there.
	Start func(ctx context.Context, chat string, task tools.AgentTask) (tasks.Started, error)
}

type agentsHTTP struct {
	AgentsOptions
	boot     string
	revision atomic.Uint64
	accounts sync.Mutex
	tasks    sync.Mutex
}

// agentsVersion orders what a client gets. Of two answers of one start of the Host about the
// same thing, the one with the higher revision was read later.
type agentsVersion struct {
	BootID   string `json:"bootId"`
	Revision uint64 `json:"revision"`
}

// NewAgentsHTTP serves AgentsPath. What changes is told on the Host's event stream by the
// services themselves. Without agents every route says that they are unavailable.
func NewAgentsHTTP(o AgentsOptions) http.Handler {
	if o.Accounts == nil || o.Tasks == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			agentsFailure(w, http.StatusServiceUnavailable, "agents_unavailable", "The coding agents are unavailable; the Host log says why.")
		})
	}
	h := &agentsHTTP{AgentsOptions: o, boot: rand.Text()}
	mux := http.NewServeMux()
	for pattern, serve := range map[string]func(http.ResponseWriter, *http.Request) error{
		"GET /v1/agents":                              h.snapshot,
		"POST /v1/agents/accounts":                    h.add,
		"PATCH /v1/agents/accounts/{id}":              h.edit,
		"DELETE /v1/agents/accounts/{id}":             h.remove,
		"PUT /v1/agents/order":                        h.order,
		"POST /v1/agents/accounts/{id}/sign-in":       h.signIn,
		"POST /v1/agents/accounts/{id}/refresh":       h.refresh,
		"POST /v1/agents/sign-ins/{id}/code":          h.code,
		"DELETE /v1/agents/sign-ins/{id}":             h.cancelSignIn,
		"POST /v1/agents/clis/{cli}/install":          h.install,
		"POST /v1/agents/clis/{cli}/update":           h.update,
		"POST /v1/agents/clis/{cli}/previous-version": h.previousVersion,
		"GET /v1/agents/tasks":                        h.list,
		"POST /v1/agents/tasks":                       h.start,
		"GET /v1/agents/tasks/{id}":                   h.read,
		"POST /v1/agents/tasks/{id}/messages":         h.message,
		"POST /v1/agents/tasks/{id}/stop":             h.stop,
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := serve(w, r); err != nil && r.Context().Err() == nil {
				agentsError(w, err)
			}
		})
	}
	return mux
}

// invalidAgents is a request that cannot be right.
type invalidAgents string

func (e invalidAgents) Error() string { return string(e) }

var (
	// ErrNoAgentChat is for a chat that cannot give work to agents.
	ErrNoAgentChat = errors.New("there is no such chat of yours")
	errNoTask      = errors.New("there is no such task")
)

func agentsFailure(w http.ResponseWriter, status int, code, message string) {
	writeSessionJSON(w, status, map[string]string{"error": code, "message": message})
}

func agentsError(w http.ResponseWriter, err error) {
	for known, answer := range map[error]struct {
		status int
		code   string
	}{
		cliagents.ErrNoAccount:  {http.StatusNotFound, "account_not_found"},
		cliagents.ErrNoAttempt:  {http.StatusNotFound, "sign_in_not_found"},
		cliagents.ErrNoCodeNow:  {http.StatusConflict, "code_not_expected"},
		cliagents.ErrOfSettings: {http.StatusConflict, "account_of_settings"},
		cliagents.ErrNoOther:    {http.StatusConflict, "no_previous_version"},
		errNoTask:               {http.StatusNotFound, "task_not_found"},
		ErrNoAgentChat:          {http.StatusNotFound, "chat_not_found"},
	} {
		if errors.Is(err, known) {
			agentsFailure(w, answer.status, answer.code, err.Error())
			return
		}
	}
	var invalid invalidAgents
	if errors.As(err, &invalid) {
		agentsFailure(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	var failure *enginebridge.Error
	if errors.As(err, &failure) {
		status := http.StatusConflict
		switch failure.Code {
		case "invalid_input":
			status = http.StatusBadRequest
		case driver.Unavailable:
			status = http.StatusServiceUnavailable
		}
		body := map[string]any{"error": failure.Code, "message": failure.Message}
		resets := failure.ResetsAt
		var none *cliagents.NoneUsable
		if errors.As(err, &none) {
			resets = none.ResetsAt
		}
		if !resets.IsZero() {
			body["resetsAt"] = resets
		}
		writeSessionJSON(w, status, body)
		return
	}
	if errors.Is(err, hostruntime.ErrHostClosed) || errors.Is(err, context.Canceled) {
		agentsFailure(w, http.StatusServiceUnavailable, "agents_unavailable", "Kami is stopping.")
		return
	}
	slog.Warn("manage the agents", "error", err)
	agentsFailure(w, http.StatusBadGateway, "agent_failed", err.Error())
}

func agentsInput(w http.ResponseWriter, r *http.Request, value any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return invalidAgents("the request is not understood: " + err.Error())
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return invalidAgents("expected one object")
	}
	return nil
}

func (h *agentsHTTP) version() agentsVersion {
	return agentsVersion{BootID: h.boot, Revision: h.revision.Add(1)}
}

// statuses lists the accounts, with lists where people's programs expect them.
func (h *agentsHTTP) statuses() ([]cliagents.AccountStatus, error) {
	all, err := h.Accounts.Status()
	for i := range all {
		if all[i].Models == nil {
			all[i].Models = []driver.Model{}
		}
	}
	return all, err
}

func (h *agentsHTTP) snapshot(w http.ResponseWriter, _ *http.Request) error {
	h.accounts.Lock() // The revision and what it stands for are read together.
	version := h.version()
	accounts, err := h.statuses()
	clis, cliErr := h.Accounts.Installs.Overview()
	h.accounts.Unlock()
	if err = errors.Join(err, cliErr); err != nil {
		return err
	}
	writeSessionJSON(w, http.StatusOK, struct {
		agentsVersion
		CLIs     []cliagents.Program       `json:"clis"`
		Accounts []cliagents.AccountStatus `json:"accounts"`
	}{version, clis, accounts})
	return nil
}

func (h *agentsHTTP) account(w http.ResponseWriter, id string) error {
	all, err := h.statuses()
	if err != nil {
		return err
	}
	at := slices.IndexFunc(all, func(s cliagents.AccountStatus) bool { return s.Account.ID == id })
	if at < 0 {
		return cliagents.ErrNoAccount
	}
	writeSessionJSON(w, http.StatusOK, all[at])
	return nil
}

// agentLogin says how to sign in to a service of OpenCode. The other CLIs need none of it.
type agentLogin struct {
	Service string         `json:"service"`
	Method  string         `json:"method"`
	APIKey  string         `json:"apiKey"`
	Answer  map[string]any `json:"answer"`
}

func (l agentLogin) request() cliagents.SignInRequest {
	return cliagents.SignInRequest{Service: l.Service, Method: l.Method, APIKey: l.APIKey, Answer: l.Answer}
}

func (h *agentsHTTP) add(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		CLI         cliagents.CLI `json:"cli"`
		Name        string        `json:"name"`
		Note        string        `json:"note"`
		ForChannels bool          `json:"forChannels"`
		agentLogin
	}
	if err := agentsInput(w, r, &in); err != nil {
		return err
	}
	spec, err := cliagents.SpecOf(in.CLI)
	if err != nil {
		return invalidAgents(err.Error())
	}
	if in.ForChannels && spec.Terminals {
		return invalidAgents(spec.Name + " cannot work for channels")
	}
	request := in.request()
	request.CLI, request.Name, request.Note, request.ForChannels = in.CLI, in.Name, in.Note, in.ForChannels
	attempt, err := h.Accounts.SignIn(request)
	if err != nil {
		return err
	}
	writeSessionJSON(w, http.StatusCreated, attempt)
	return nil
}

func (h *agentsHTTP) signIn(w http.ResponseWriter, r *http.Request) error {
	var in agentLogin
	if err := agentsInput(w, r, &in); err != nil {
		return err
	}
	request := in.request()
	request.Account, request.Again = r.PathValue("id"), true
	attempt, err := h.Accounts.SignIn(request)
	if err != nil {
		return err
	}
	writeSessionJSON(w, http.StatusCreated, attempt)
	return nil
}

func (h *agentsHTTP) code(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := agentsInput(w, r, &in); err != nil {
		return err
	}
	if in.Code = strings.TrimSpace(in.Code); in.Code == "" || strings.ContainsAny(in.Code, "\r\n") {
		return invalidAgents("that is not a code")
	}
	id := r.PathValue("id")
	if err := h.Accounts.GiveCode(id, in.Code); err != nil {
		return err
	}
	attempt, err := h.Accounts.Attempt(id)
	if err != nil {
		return err
	}
	writeSessionJSON(w, http.StatusOK, attempt)
	return nil
}

func (h *agentsHTTP) cancelSignIn(w http.ResponseWriter, r *http.Request) error {
	if err := h.Accounts.CancelSignIn(r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *agentsHTTP) edit(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name    *string `json:"name"`
		Note    *string `json:"note"`
		Enabled *bool   `json:"enabled"`
	}
	if err := agentsInput(w, r, &in); err != nil {
		return err
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return invalidAgents("an account needs a name")
	}
	account, err := h.Accounts.Edit(r.PathValue("id"), cliagents.Edit{Name: in.Name, Note: in.Note, Enabled: in.Enabled})
	if err != nil {
		return err
	}
	return h.account(w, account.ID)
}

// remove asks back while tasks use the account, because they are stopped with it.
func (h *agentsHTTP) remove(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	all, err := h.statuses()
	if err != nil {
		return err
	}
	at := slices.IndexFunc(all, func(s cliagents.AccountStatus) bool { return s.Account.ID == id })
	if at < 0 {
		return cliagents.ErrNoAccount
	}
	if all[at].Account.Source != cliagents.SignedIn {
		return cliagents.ErrOfSettings // Before any task is stopped for nothing.
	}
	using, err := h.using(r.Context(), id)
	if err != nil {
		return err
	}
	if len(using) > 0 && r.URL.Query().Get("stopActivity") != "true" {
		writeSessionJSON(w, http.StatusConflict, map[string]any{"error": "account_in_use", "message": "Tasks work on this account. Removing it stops them.", "tasks": using})
		return nil
	}
	for _, status := range using {
		if status.Task.Lead != "" {
			_, err = h.Tasks.StopHelper(r.Context(), status.Task.Lead, status.Task.ID)
		} else {
			err = h.Tasks.Stop(r.Context(), "", status.Task.ID)
		}
		if err != nil {
			return err
		}
	}
	if err := h.Accounts.Remove(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// using lists the unfinished tasks and helpers on an account.
func (h *agentsHTTP) using(ctx context.Context, account string) ([]tasks.Status, error) {
	all, err := h.Tasks.List(ctx, "")
	if err != nil {
		return nil, err
	}
	var using []tasks.Status
	for _, task := range all {
		for _, status := range append([]tasks.Status{task}, task.Helpers...) {
			if status.Agent != nil && status.Agent.Account == account && !(enginebridge.RunState{Execution: status.State}).Terminal() {
				using = append(using, status)
			}
		}
	}
	return using, nil
}

func (h *agentsHTTP) order(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Accounts []string `json:"accounts"`
	}
	if err := agentsInput(w, r, &in); err != nil {
		return err
	}
	if len(in.Accounts) == 0 || len(slices.Compact(slices.Sorted(slices.Values(in.Accounts)))) != len(in.Accounts) {
		return invalidAgents("accounts lists each account once, the first choice first")
	}
	if err := h.Accounts.Reorder(in.Accounts); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// refresh reads the quota again if the last answer is older than a minute. If the CLI does
// not answer, the account says so beside the last good answer.
func (h *agentsHTTP) refresh(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if _, err := h.Accounts.Quota(r.Context(), id); r.Context().Err() != nil {
		return err
	}
	return h.account(w, id)
}

func (h *agentsHTTP) install(w http.ResponseWriter, r *http.Request) error {
	return h.change(w, r, h.Accounts.Installs.Install)
}

func (h *agentsHTTP) update(w http.ResponseWriter, r *http.Request) error {
	return h.change(w, r, h.Accounts.Installs.Update)
}

func (h *agentsHTTP) previousVersion(w http.ResponseWriter, r *http.Request) error {
	return h.change(w, r, func(_ context.Context, cli cliagents.CLI) (string, error) {
		state, err := h.Accounts.Installs.Store.Read()
		if err != nil {
			return "", err
		}
		version := state.Installed[cli].Version
		if version == "" {
			return "", cliagents.ErrNoOther
		}
		return h.Accounts.Installs.Hold(cli, version)
	})
}

func (h *agentsHTTP) change(w http.ResponseWriter, r *http.Request, work func(context.Context, cliagents.CLI) (string, error)) error {
	spec, err := cliagents.SpecOf(cliagents.CLI(r.PathValue("cli")))
	if err != nil {
		agentsFailure(w, http.StatusNotFound, "cli_not_found", err.Error())
		return nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), installWait)
	defer cancel()
	status := http.StatusOK
	if _, err := work(ctx, spec.ID); ctx.Err() != nil && r.Context().Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		status = http.StatusAccepted // The event stream tells how it ends.
	} else if err != nil {
		return err
	}
	all, err := h.Accounts.Installs.Overview()
	if err != nil {
		return err
	}
	for _, program := range all {
		if program.ID == spec.ID {
			writeSessionJSON(w, status, program)
		}
	}
	return nil
}

func (h *agentsHTTP) list(w http.ResponseWriter, r *http.Request) error {
	h.tasks.Lock()
	version := h.version()
	all, err := h.Tasks.List(r.Context(), r.URL.Query().Get("sessionId"))
	h.tasks.Unlock()
	if err != nil {
		return err
	}
	if r.URL.Query().Get("active") == "true" {
		all = slices.DeleteFunc(all, func(s tasks.Status) bool { return (enginebridge.RunState{Execution: s.State}).Terminal() })
	}
	writeSessionJSON(w, http.StatusOK, struct {
		agentsVersion
		Tasks []tasks.Status `json:"tasks"`
	}{version, all})
	return nil
}

func (h *agentsHTTP) start(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		SessionID           string   `json:"sessionId"`
		Description         string   `json:"description"`
		Job                 string   `json:"job"`
		Prompt              string   `json:"prompt"`
		CLI                 string   `json:"cli"`
		Account             string   `json:"account"`
		Model               string   `json:"model"`
		Effort              string   `json:"effort"`
		CWD                 string   `json:"cwd"`
		AlsoWrite           []string `json:"alsoWrite"`
		Worktree            bool     `json:"worktree"`
		IncludeConversation bool     `json:"includeConversation"`
	}
	if err := agentsInput(w, r, &in); err != nil {
		return err
	}
	started, err := h.Start(r.Context(), in.SessionID, tools.AgentTask{Description: in.Description, Job: in.Job, Prompt: in.Prompt, Agent: in.CLI, Account: in.Account,
		Model: in.Model, Effort: in.Effort, CWD: in.CWD, AlsoWrite: in.AlsoWrite, Worktree: in.Worktree, IncludeConversation: in.IncludeConversation})
	if err != nil {
		return err
	}
	writeSessionJSON(w, http.StatusCreated, started)
	return nil
}

func (h *agentsHTTP) task(r *http.Request) (tasks.Task, error) {
	task, found := h.Tasks.Task(r.PathValue("id"))
	if !found || task.Deleting {
		return tasks.Task{}, errNoTask
	}
	return task, nil
}

func (h *agentsHTTP) read(w http.ResponseWriter, r *http.Request) error {
	task, err := h.task(r)
	if err != nil {
		return err
	}
	h.tasks.Lock()
	version := h.version()
	detail, err := h.Tasks.Read(r.Context(), "", task.ID)
	h.tasks.Unlock()
	if err != nil {
		return err
	}
	writeSessionJSON(w, http.StatusOK, struct {
		agentsVersion
		tasks.Detail
	}{version, detail})
	return nil
}

func (h *agentsHTTP) message(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text       string `json:"text"`
		QuestionID string `json:"questionId"`
	}
	if err := agentsInput(w, r, &in); err != nil {
		return err
	}
	task, err := h.task(r)
	if err != nil {
		return err
	}
	if task.Lead != "" {
		return invalidAgents("a helper takes messages from its orchestrator; write to the task instead")
	}
	if err := h.Tasks.Send(r.Context(), tasks.Message{ID: task.ID, Text: in.Text, Question: in.QuestionID}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func (h *agentsHTTP) stop(w http.ResponseWriter, r *http.Request) error {
	task, err := h.task(r)
	if err != nil {
		return err
	}
	if task.Lead != "" {
		_, err = h.Tasks.StopHelper(r.Context(), task.Lead, task.ID)
	} else {
		err = h.Tasks.Stop(r.Context(), "", task.ID)
	}
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
