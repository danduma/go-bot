package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/tools"
	"kami/internal/apps"
	"kami/internal/cliagents/driver"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/executor"
	"kami/internal/httpapi"
)

// openPrograms starts programs without limits and keeps the limits they should have had.
type openPrograms struct {
	mu     sync.Mutex
	access []executor.Access
}

func (p *openPrograms) Program(access executor.Access, environment []string, path string, arguments ...string) (*executor.Program, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.access = append(p.access, access)
	command := exec.Command(path, arguments...)
	command.Env = append([]string{}, environment...)
	return executor.NewProgram(command), nil
}

type jobReport struct {
	chat, id, text string
	quiet          bool
}

type appJobsFixture struct {
	*appFetchFixture
	host    *appJobs
	service *apps.JobService
	reports chan jobReport
}

// newAppJobsFixture works in a folder with a short name, because sockets need one.
func newAppJobsFixture(t *testing.T, root string, programs driver.Programs) *appJobsFixture {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("needs Node")
	}
	base, _, models := newAppAskFixture(t)
	f := &appJobsFixture{appFetchFixture: base, reports: make(chan jobReport, 4)}
	f.host = &appJobs{store: base.store, account: base.account, private: filepath.Join(root, ".dsh"), node: node, programs: programs,
		tools: func(_ context.Context, task cliagent.ToolSession) ([]agent.Tool, error) {
			if task.Options.Parent != base.account.Snapshot().MainSessionID || task.Options.Channel != "" {
				t.Errorf("the tools were asked for as %+v", task.Options)
			}
			workspace := task.Options.Workspace
			return []agent.Tool{appTool{store: base.store}, showAppTool{store: base.store}, tools.Present{Workspace: workspace, CWD: func() string { return workspace }}}, nil
		},
		chat: func() string { return base.account.Snapshot().MainSessionID },
		deliver: func(_ context.Context, chat, id, text string, quiet bool) error {
			f.reports <- jobReport{chat, id, text, quiet}
			return nil
		}}
	fetch := newAppFetch(base.store, base.account, nil, nil, appNetwork{})
	f.service = f.host.service(fetch, newAppAsk(base.store, base.account, models))
	base.handler = httpapi.Authenticate("host-token", withAppJobs(f.service, base.handler))
	return f
}

func (f *appJobsFixture) start() {
	f.t.Helper()
	stop, err := f.host.start(f.t.Context(), f.service)
	if err != nil {
		f.t.Fatal(err)
	}
	f.store.OnGrantsChanged = f.service.Replan
	f.t.Cleanup(stop)
}

func shortFolder(t *testing.T, parent string) string {
	t.Helper()
	root, err := os.MkdirTemp(parent, "kj-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}

func (f *appJobsFixture) publishJob(script string) apps.App {
	f.t.Helper()
	app := f.own()
	for name, text := range map[string]string{
		"kami.json":        `{"jobs":[{"name":"refresh","script":"jobs/refresh.mjs","everyMinutes":15}]}`,
		"jobs/refresh.mjs": script,
		"build/index.html": "<h1>Dashboard</h1>",
	} {
		path := filepath.Join(app.ProjectPath, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			f.t.Fatal(err)
		}
	}
	if _, err := f.store.PublishFiles(f.t.Context(), app.ID, app.ProjectPath, "build"); err != nil {
		f.t.Fatal(err)
	}
	return app
}

// ran waits until the only job of the app has run, and returns what its owner sees.
func (f *appJobsFixture) ran(app apps.App) apps.JobView {
	f.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var list struct{ Jobs []apps.JobView }
		if err := json.Unmarshal([]byte(f.call("GET", "/v1/apps/"+app.ID+"/jobs", "", 200)), &list); err != nil {
			f.t.Fatal(err)
		}
		if len(list.Jobs) == 1 && list.Jobs[0].LastRunAt != "" {
			return list.Jobs[0]
		}
	}
	f.t.Fatal("the job did not run")
	return apps.JobView{}
}

func TestAppJobRunsWithinItsBoundsAndWithoutTheHostsVariables(t *testing.T) {
	t.Setenv("HOST_API_TOKEN", "synthetic-secret")
	root, programs := shortFolder(t, ""), &openPrograms{}
	f := newAppJobsFixture(t, root, programs)
	app := f.publishJob(`
import { writeFile, readdir } from 'node:fs/promises'
import { tmpdir } from 'node:os'
await writeFile(tmpdir() + '/note.txt', 'x')
await kami.records.collection('seen').put({ names: Object.keys(process.env).sort(), written: await readdir(tmpdir()),
  tools: (await kami.tools.list()).map(tool => tool.name), project: (await readdir('.')).sort() }, 'one')`)
	f.start()
	if job := f.ran(app); job.LastError != "" || job.Name != "refresh" || job.NextRunAt == "" {
		t.Fatalf("%+v", job)
	}
	record, err := f.store.GetRecord(t.Context(), app.ID, "seen", "one")
	if err != nil {
		t.Fatal(err)
	}
	var seen struct{ Names, Written, Tools, Project []string }
	if err := json.Unmarshal(record.Value, &seen); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(seen.Names, "HOST_API_TOKEN") || strings.Contains(string(record.Value), "synthetic-secret") {
		t.Error("the job has the Host's secrets:", seen.Names)
	}
	if !slices.Equal(seen.Written, []string{"note.txt"}) || !slices.Equal(seen.Tools, []string{"present"}) || !slices.Equal(seen.Project, []string{"build", "jobs", "kami.json"}) {
		t.Errorf("%s", record.Value)
	}
	access := programs.access
	if len(access) != 1 {
		t.Fatalf("%d runs", len(access))
	}
	got := access[0]
	if got.Owner || len(got.Write)+len(got.Look) != 0 || len(got.Own) != 1 || len(got.Read) != 2 || len(got.Groups) != 2 ||
		!slices.Equal(got.Connect, []string{filepath.Dir(f.host.socket())}) || !slices.Equal(got.Hidden, []string{filepath.Join(root, ".dsh")}) {
		t.Errorf("%+v", got)
	}
	if _, err := os.Stat(got.Own[0]); !errors.Is(err, os.ErrNotExist) {
		t.Error("the temporary folder is still there:", err)
	}
}

func TestAppJobFailureGoesToTheMainChat(t *testing.T) {
	f := newAppJobsFixture(t, shortFolder(t, ""), &openPrograms{})
	app := f.publishJob(`throw new Error('no such city')`)
	f.start()
	select {
	case got := <-f.reports:
		if got.chat != f.account.Snapshot().MainSessionID || got.quiet || !strings.Contains(got.text, `"refresh"`) || !strings.Contains(got.text, app.ID) || !strings.Contains(got.text, "no such city") {
			t.Fatalf("%+v", got)
		}
		// A report that was cut off is sent again as the same message.
		failure := apps.JobFailure{App: app.ID, Name: "refresh", Since: "a"}
		for range 2 {
			if err := f.host.report(t.Context(), failure); err != nil {
				t.Fatal(err)
			}
		}
		if first, second := <-f.reports, <-f.reports; first.id != second.id || first.id == got.id {
			t.Error(first.id, second.id, got.id)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("nothing was reported")
	}
	if job := f.ran(app); !strings.Contains(job.LastError, "ended with code 1") {
		t.Errorf("%+v", job)
	}
}

func TestAppJobStopsWhenItsTimeIsUp(t *testing.T) {
	f := newAppJobsFixture(t, shortFolder(t, ""), &openPrograms{})
	folder := t.TempDir()
	job := apps.JobProcess{App: "app", Name: "refresh", Folder: folder, Script: filepath.Join(folder, "job.mjs"),
		Runtime: filepath.Join(folder, "runtime.mjs"), Temporary: t.TempDir(), Session: "synthetic-session", Socket: f.host.socket()}
	for path, text := range map[string]string{job.Script: `console.error('waits'); setInterval(() => {}, 1000)`, job.Runtime: ""} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	started := time.Now()
	if err := f.host.run(ctx, job); err == nil || !strings.Contains(err.Error(), "waits") {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 15*time.Second {
		t.Error("it took", took)
	}
}

func TestMarketAppHasNoJobsOnTheHost(t *testing.T) {
	f := newAppJobsFixture(t, shortFolder(t, ""), &openPrograms{})
	market := f.install(`{"jobs":[{"name":"refresh","script":"kami.json","everyMinutes":1}]}`)
	own := f.publishJob("")
	f.start()
	f.ran(own)
	if got := strings.TrimSpace(f.call("GET", "/v1/apps/"+market.ID+"/jobs", "", 200)); got != `{"jobs":[]}` {
		t.Fatal(got)
	}
	f.call("GET", "/v1/apps/6d1f3c1e-0000-4000-8000-000000000000/jobs", "", 404)
}
