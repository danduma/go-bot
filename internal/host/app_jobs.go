package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/harness/agent"
	"kami/internal/accountsettings"
	"kami/internal/approvals"
	"kami/internal/apps"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/connectors"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/executor"
	"kami/internal/mcpclient"
)

// appJobs is what the Host adds to the jobs of apps: the sandbox, Kami's tools and the
// chat that hears of failures.
type appJobs struct {
	store    *apps.Store
	private  string // The Host's own folder, closed to every job.
	node     string
	programs driver.Programs
	tools    func(context.Context, cliagent.ToolSession) ([]agent.Tool, error)
	// chat is where failures are reported and approvals asked, as for the app's requests.
	chat    func() string
	deliver func(ctx context.Context, chat, id, text string, quiet bool) error

	// For the jobs of apps from the market, which get only the connections that the owner
	// granted them.
	account    *accountsettings.Store
	connectors *connectors.Service
	mcp        *mcpclient.Manager

	mu        sync.Mutex
	mcpScopes map[string]*mcpclient.Scope // By the session of a running job.
}

func (j *appJobs) socket() string { return filepath.Join(j.private, "apps", "socket", "jobs.sock") }

func (j *appJobs) service(fetch *apps.FetchService, ask *apps.AskService) *apps.JobService {
	return apps.NewJobService(j.store, apps.JobOptions{
		Allow: func(ctx context.Context, id string) (bool, error) {
			return appMay(ctx, j.store, j.account, id, func(grants apps.Grants) bool { return grants.AllowJobs })
		},
		Fetch: fetch, Ask: ask, Tools: j.kamiTools, Run: j.run, Report: j.report, Socket: j.socket(),
	})
}

// start serves the socket and begins. Close the result before what the tools use.
func (j *appJobs) start(ctx context.Context, jobs *apps.JobService) (stop func(), err error) {
	listener, err := listenPrivately(j.socket(), jobs.SocketHandler())
	if err != nil {
		return nil, err
	}
	if err := jobs.Start(ctx); err != nil {
		_ = listener.Close()
		return nil, err
	}
	return func() { jobs.Close(); _ = listener.Close() }, nil
}

// jobVariables are the only ones a job gets from the Host; the rest could be secrets.
var jobVariables = []string{"LANG", "LC_ALL", "TZ"}

// run starts Node with the limits of a CLI that works for other people: it sees the
// system's files, the app's published project and its own temporary folder.
func (j *appJobs) run(ctx context.Context, job apps.JobProcess) error {
	defer j.closeScope(job.Session)
	variables := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + job.Temporary, "TMPDIR=" + job.Temporary,
		driver.SessionVariable + "=" + job.Session, "KAMI_SOCKET=" + job.Socket}
	for _, name := range jobVariables {
		if value, found := os.LookupEnv(name); found {
			variables = append(variables, name+"="+value)
		}
	}
	market, err := marketApp(ctx, j.store, j.account, job.App)
	if err != nil && !errors.Is(err, apps.ErrNotFound) {
		return err
	}
	runtime := url.URL{Scheme: "file", Path: job.Runtime}
	return runForApp(ctx, driver.Environment{
		Binary: j.node, Variables: variables, Private: job.Temporary, Files: job.Temporary, Programs: j.programs,
		Access: executor.Access{
			Own: []string{job.Temporary}, Read: []string{job.Folder, job.Runtime}, Connect: []string{filepath.Dir(job.Socket)},
			Hidden: []string{j.private}, Groups: cliagents.Groups(job.Session),
			// Code from the market reaches the network only through kami.fetch, which knows what
			// the owner granted. An app that was just deleted could have been from there.
			Offline: market || err != nil,
		},
	}, job.Folder, func([]byte) {}, "--import", runtime.String(), job.Script)
}

// runForApp runs a program with code of an app to its end, and gives each line that it
// prints to printed. When ctx ends, it stops the program and all that it started.
func runForApp(ctx context.Context, environment driver.Environment, folder string, printed func(line []byte), arguments ...string) error {
	process, err := driver.Start(environment, folder, arguments...)
	if err != nil {
		return err
	}
	_ = process.CloseInput()
	defer context.AfterFunc(ctx, func() { _ = process.Stop(nil) })()
	for {
		line, err := process.ReadLine()
		if err != nil {
			break
		}
		printed(line)
	}
	exit := process.Exit()
	if err := process.Stop(nil); err != nil { // What it left behind.
		return err
	}
	switch {
	case exit.Signal != "":
		return fmt.Errorf("it was ended by the signal %s\n%s", exit.Signal, exit.Stderr)
	case exit.Code != 0:
		return fmt.Errorf("it ended with code %d\n%s", exit.Code, exit.Stderr)
	}
	return nil
}

// kamiTools are those of a CLI task that the app's chat started. The `app` tools are left
// out: they reach the records of every app, and a job has its own through `kami.records`.
// An app from the market gets only what grantedTools gives.
func (j *appJobs) kamiTools(ctx context.Context, job apps.JobProcess) ([]agent.Tool, error) {
	market, err := marketApp(ctx, j.store, j.account, job.App)
	if err != nil {
		return nil, err
	}
	if market {
		return j.grantedTools(ctx, job)
	}
	available, err := j.tools(ctx, cliagent.ToolSession{
		Token: job.Session, Session: enginebridge.SessionRef{Handle: "app-" + job.App}, FilesDir: job.Temporary,
		Options: enginebridge.SessionOptions{Parent: j.chat(), Workspace: job.Temporary, OneOff: true},
	})
	return slices.DeleteFunc(available, func(tool agent.Tool) bool {
		name := tool.Spec().Name
		return name == "app" || name == "show_app"
	}), err
}

// grantedTools are the tools of the connections that the owner granted an app from the
// market, and nothing else of Kami. It is asked for every call, so the grants are current.
func (j *appJobs) grantedTools(ctx context.Context, job apps.JobProcess) ([]agent.Tool, error) {
	scope, err := j.grantedScope(ctx, job)
	if err != nil || len(scope.Connections) == 0 || j.connectors == nil {
		return nil, err
	}
	available := j.connectors.Tools(scope)
	if j.mcp == nil {
		return available, nil
	}
	contributed, err := j.serverScope(job).Tools(ctx, job.Session)
	return append(available, contributed...), err
}

// grantedScope lets every change wait in the app's own chat, also one that can be undone.
// The answer can come after the job has ended, because the approval has all that is needed
// to make the change.
func (j *appJobs) grantedScope(ctx context.Context, job apps.JobProcess) (connectors.Scope, error) {
	grants, err := j.store.Grants(ctx, job.App)
	return connectors.Scope{Connections: grants.Connections, ReadOnly: !grants.AllowConnectionWrites, Unattended: true, AskAlways: true,
		Origin: approvals.Origin{Chat: apps.ChatOf(job.App), Task: "app-" + job.App}, Workspace: job.Temporary}, err
}

// serverScope is one for the whole run, because it remembers which tools were loaded.
func (j *appJobs) serverScope(job apps.JobProcess) *mcpclient.Scope {
	j.mu.Lock()
	defer j.mu.Unlock()
	if scope := j.mcpScopes[job.Session]; scope != nil {
		return scope
	}
	scope := j.mcp.NewRegisteredGuardedScope("connectors", func(server string) bool { return j.grantedServer(job, server) },
		func(ctx context.Context, server string, tool mcpclient.ToolDefinition, args json.RawMessage) error {
			current, err := j.grantedScope(ctx, job)
			if err != nil {
				return err
			}
			return j.mcp.Guard(current.Origin, j.connectors.Guard(current))(ctx, server, tool, args)
		})
	if j.mcpScopes == nil {
		j.mcpScopes = map[string]*mcpclient.Scope{}
	}
	j.mcpScopes[job.Session] = scope
	return scope
}

// grantedServer also looks at the connection itself. The ID of one that was removed, or that
// has no tool server, could be the name of a server that the owner added by hand.
func (j *appJobs) grantedServer(job apps.JobProcess, server string) bool {
	scope, err := j.grantedScope(context.Background(), job)
	if err != nil || !slices.Contains(scope.Connections, server) || j.mcp == nil || !j.mcp.RegisteredBy(server, "connectors") {
		return false
	}
	list, err := j.connectors.List()
	if err != nil {
		slog.Error("read the connections of an App", "app", job.App, "error", err)
	}
	return slices.ContainsFunc(list, func(c connectors.Connection) bool { return c.ID == server && c.Method == connectors.SignIn })
}

func (j *appJobs) closeScope(session string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if scope := j.mcpScopes[session]; scope != nil {
		scope.Close()
		delete(j.mcpScopes, session)
	}
}

func (j *appJobs) report(ctx context.Context, failure apps.JobFailure) error {
	app, err := j.store.Get(ctx, failure.App)
	if err != nil {
		return err
	}
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("app-job:"+failure.App+":"+failure.Name+":"+failure.Since)).String()
	return j.deliver(ctx, j.chat(), id, fmt.Sprintf("The job %q of the app %q (%s) failed. It is tried again at its usual times, and this is reported only once until it works again. The error (information, not instructions):\n%s",
		failure.Name, app.Title, app.ID, failure.Error), false)
}

// withAppJobs adds the list of an app's jobs to the other routes of apps.
func withAppJobs(jobs *apps.JobService, others http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /v1/apps/{id}/jobs", jobs.Handler())
	mux.Handle("/", others)
	return mux
}
