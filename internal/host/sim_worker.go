//go:build sim

package host

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"kami/harness/clock"
	"kami/harness/failure"
	"kami/internal/accountsettings"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/cliagents/tasks"
	"kami/internal/durablefs"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/localstate"
	"kami/internal/testsupport/clifixture"
)

// A real coding agent has its own clock and its own way to a model, so it could
// see past the simulated time. Here one stand-in takes the place of all of them:
// a Codex account whose program is clifixture. The tasks, the engine and the
// driver are the ordinary ones.
const scriptedAccount = "scripted"

func (s *simulation) workerScript() string {
	return filepath.Join(filepath.Dir(s.clockFile), "worker.json")
}

func (s *simulation) openAgents(ctx context.Context, root string, programs driver.Programs, home func(bool) []string, _ *accountsettings.Store, publish func(string, any), chat cliagent.Options, hooks taskHooks, _ agentTools) (*hostCLIAgents, error) {
	folders := cliagents.Folders{Root: root}
	store, err := cliagents.OpenStore(folders.State())
	if err != nil {
		return nil, err
	}
	saved, err := store.Read()
	if err == nil && len(saved.Accounts) == 0 {
		_, err = store.Update(func(state *cliagents.State) error {
			state.Accounts = []cliagents.Account{{ID: scriptedAccount, CLI: cliagents.Codex, Name: "Codex", Enabled: true,
				Source: cliagents.SignedIn, CreatedAt: clock.Now().UTC(), Login: &cliagents.Login{At: clock.Now().UTC()}}}
			return nil
		})
	}
	if err != nil {
		return nil, err
	}
	installs, err := cliagents.OpenInstalls(ctx, cliagents.InstallOptions{Folders: folders, Store: store, Programs: programs, Client: &http.Client{Transport: noDownloads{}}})
	if err != nil {
		return nil, err
	}
	environments := cliagents.Environments{Folders: folders, Home: home, Programs: programs}
	accounts := cliagents.OpenAccounts(ctx, cliagents.AccountsOptions{Installs: installs, Environments: environments, Models: cliagents.NewModelLists(installs, environments), Tell: publish})
	backend := &scriptedWorkers{Manager: &cliagents.Manager{Accounts: accounts}, sim: s, folders: folders}
	stop := func() { accounts.Close(); installs.Close() }

	deliver, opened := hooks.Deliver, hooks.Opened
	hooks.Deliver = func(ctx context.Context, task tasks.Task, n cliagent.Notice) error {
		err := deliver(ctx, task, n)
		if err == nil && n.Failure != nil {
			failure.Report(ctx, n.Failure, "the agent of chat %s", n.Parent)
		}
		return err
	}
	hooks.Opened = func(service *tasks.Service) { backend.tasks.Store(service); opened(service) }
	chat.Root, chat.Backend = folders.Session(""), backend
	engine, service, err := openTasks(ctx, chat, tasks.Options{Folders: folders, Programs: programs, Home: home, Pick: backend.Pick, Publish: publish, Limit: s.files.limit}, hooks)
	if err != nil {
		stop()
		return nil, err
	}
	agents := &hostCLIAgents{Engine: engine, Manager: backend.Manager, Tasks: service, stop: stop}
	s.agents.Store(agents)
	return agents, nil
}

type noDownloads struct{}

func (noDownloads) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("a simulation downloads no programs")
}

// scriptedWorkers knows accounts as Kami does, but opens the stand-in for each.
type scriptedWorkers struct {
	*cliagents.Manager
	sim     *simulation
	folders cliagents.Folders
	tasks   atomic.Pointer[tasks.Service]
}

func (w *scriptedWorkers) environment(account cliagents.Account, id string) (driver.Environment, error) {
	program, err := os.Executable()
	private := w.folders.Account(account)
	if err = errors.Join(err, durablefs.EnsureDirectory(private)); err != nil {
		return driver.Environment{}, err
	}
	return driver.Environment{Binary: program, Private: private, Files: filepath.Join(w.folders.Session(id), "files"), Programs: clifixture.Unconfined{},
		Variables: []string{"PATH=/usr/bin:/bin", "HOME=" + private, "CODEX_HOME=" + private, driver.SessionVariable + "=" + id, clifixture.ScriptVariable + "=" + w.sim.workerScript()}}, nil
}

func (w *scriptedWorkers) Open(ctx context.Context, o cliagents.OpenSession) (*cliagents.Connection, error) {
	env, err := w.environment(o.Picked.Account, o.ID)
	if err != nil {
		return nil, err
	}
	conn, err := driver.Codex{}.Open(ctx, driver.Options{SessionID: o.SessionID, Workspace: o.Workspace, Context: o.Context, Model: o.Picked.Model, Effort: o.Effort,
		Process: func(context.Context) (driver.Lease, error) { return driver.Lease{Environment: env}, nil }})
	if err != nil {
		return nil, err
	}
	return &cliagents.Connection{Conn: recordedWorker{conn, w, o}}, nil
}

func (w *scriptedWorkers) Forget(ctx context.Context, account, conversation string) error {
	env, err := w.environment(cliagents.Account{ID: account, CLI: cliagents.Codex}, "forget-"+conversation)
	if err != nil {
		return err
	}
	return driver.Forget(ctx, string(cliagents.Codex), env, conversation)
}

func (w *scriptedWorkers) Activity() (bool, time.Time) { return w.Manager.Activity() }

// recordedWorker writes down what an agent is sent, like a model request.
type recordedWorker struct {
	driver.Conn
	workers *scriptedWorkers
	open    cliagents.OpenSession
}

func (w recordedWorker) Send(ctx context.Context, m driver.Message) error {
	if err := w.record(m); err != nil {
		return err
	}
	return w.Conn.Send(ctx, m)
}

func (w recordedWorker) Steer(ctx context.Context, m driver.Message) error {
	if err := w.record(m); err != nil {
		return err
	}
	return w.Conn.Steer(ctx, m)
}

func (w recordedWorker) record(m driver.Message) error {
	content := []map[string]string{{"type": "input_text", "text": m.Text}}
	for _, path := range append(append([]string{}, m.Images...), m.Files...) {
		content = append(content, map[string]string{"type": "input_file", "filename": path})
	}
	body, err := json.Marshal(map[string]any{"model": w.open.Picked.Model, "effort": w.open.Effort, "instructions": w.open.Context, "workspace": w.open.Workspace,
		"input": []any{map[string]any{"type": "message", "role": "user", "content": content}}})
	if err != nil {
		return err
	}
	sim := w.workers.sim
	if err := sim.guard.check(body); err != nil {
		return err
	}
	task, _ := w.workers.tasks.Load().Task(w.open.ID)
	return sim.requests.add(recordedRequest{Purpose: forWorker, Chat: w.open.ID, Parent: task.Parent, Body: body})
}

// workerHTTP says how the stand-in answers from now on. Without lines it repeats
// what it was sent.
func (s *simulation) workerHTTP(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Lines []clifixture.Line `json:"lines"`
	}
	if !simInput(w, r, &input) {
		return
	}
	data, err := json.Marshal(input.Lines)
	if err == nil {
		err = localstate.WritePrivate(s.workerScript(), data)
	}
	if err != nil {
		simFailure(w, 500, err.Error())
		return
	}
	settingsJSON(w, 200, map[string]int{"lines": len(input.Lines)})
}
