package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/internal/modeldata"
)

// runNode runs a real job without the sandbox, which the Host adds.
func runNode(ctx context.Context, job JobProcess) error {
	command := exec.CommandContext(ctx, "node", "--import", "file://"+job.Runtime, job.Script)
	command.Dir = job.Folder
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "TMPDIR=" + job.Temporary, "KAMI_SESSION=" + job.Session, "KAMI_SOCKET=" + job.Socket}
	var output bytes.Buffer
	command.Stderr = &output
	if err := command.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, output.String())
	}
	return nil
}

// jobTool is a synthetic tool of Kami's.
type jobTool struct {
	name string
	run  func() string
}

func (t jobTool) Spec() agent.ToolSpec                                     { return agent.ToolSpec{Name: t.name} }
func (jobTool) Validate(json.RawMessage) error                             { return nil }
func (t jobTool) Execute(context.Context, json.RawMessage) (string, error) { return t.run(), nil }

type jobFixture struct {
	t       *testing.T
	root    string
	store   *Store
	options JobOptions
	limit   time.Duration
	service *JobService
	stop    func()

	mu         sync.Mutex
	runs       []string
	reports    []JobFailure
	unreported bool // Reports cannot be delivered.
}

func newJobFixture(t *testing.T, run func(context.Context, JobProcess) error) *jobFixture {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("needs Node")
	}
	f := &jobFixture{t: t, root: t.TempDir(), limit: time.Minute}
	fetch, _, _ := fetchFixture(t, func(http.ResponseWriter, *http.Request) {})
	f.options = JobOptions{Fetch: fetch, Run: run,
		Tools: func(context.Context, JobProcess) ([]agent.Tool, error) { return nil, nil },
		Report: func(_ context.Context, failure JobFailure) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.unreported {
				return errors.New("the chat is not there")
			}
			f.reports = append(f.reports, failure)
			return nil
		}}
	f.open()
	t.Cleanup(func() { f.close() })
	return f
}

func (f *jobFixture) open() {
	f.t.Helper()
	var err error
	if f.store, err = Open(filepath.Join(f.root, "apps", "apps.sqlite"), filepath.Join(f.root, "projects")); err != nil {
		f.t.Fatal(err)
	}
}

func (f *jobFixture) start() {
	f.t.Helper()
	// Not in t.TempDir: the name of a socket has to be short.
	folder, err := os.MkdirTemp("", "kj-")
	if err != nil {
		f.t.Fatal(err)
	}
	options := f.options
	options.Socket = filepath.Join(folder, "s")
	options.Allow = grantedTo(f.store, func(g Grants) bool { return g.AllowJobs })
	if options.Ask == nil {
		options.Ask = askService(f.store, &scriptedAsk{fail: errors.New("no job here asks")})
	}
	run := options.Run
	options.Run = func(ctx context.Context, job JobProcess) error {
		f.mu.Lock()
		f.runs = append(f.runs, job.Name)
		f.mu.Unlock()
		return run(ctx, job)
	}
	f.service = NewJobService(f.store, options)
	f.service.limit = f.limit
	listener, err := net.Listen("unix", options.Socket)
	if err != nil {
		f.t.Fatal(err)
	}
	server := &http.Server{Handler: f.service.SocketHandler()}
	go server.Serve(listener)
	f.store.OnChange(f.service.Changed)
	f.store.OnGrantsChanged = f.service.Replan
	if err := f.service.Start(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	f.stop = func() {
		f.store.OnChange(nil)
		f.store.OnGrantsChanged = nil
		f.service.Close()
		server.Close()
		os.RemoveAll(folder)
	}
}

func (f *jobFixture) close() {
	if f.stop != nil {
		f.stop()
		f.stop = nil
	}
	f.store.Close()
}

func (f *jobFixture) publish(id string, files map[string]string) {
	f.t.Helper()
	app, err := f.store.Get(f.t.Context(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	writeTree(f.t, app.ProjectPath, map[string]string{"dist/index.html": "<h1>Dashboard</h1>"})
	writeTree(f.t, app.ProjectPath, files)
	if _, err := f.store.PublishFiles(f.t.Context(), id, app.ProjectPath, "dist"); err != nil {
		f.t.Fatal(err)
	}
	if f.stop == nil {
		return
	}
	index, err := f.store.index(id)
	if err != nil {
		f.t.Fatal(err)
	}
	f.until("the plan of the new build", func() bool {
		f.service.mu.Lock()
		defer f.service.mu.Unlock()
		return f.service.planned[id] == index.published()
	})
}

func (f *jobFixture) until(what string, reached func() bool) {
	f.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !reached(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			rows, err := f.store.jobRows(context.Background(), "")
			f.t.Fatalf("not reached: %s; jobs %+v %v", what, rows, err)
		}
	}
}

func (f *jobFixture) counts() (runs, reports int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.runs), len(f.reports)
}

func (f *jobFixture) row(id string) jobRow {
	f.t.Helper()
	rows, err := f.store.jobRows(f.t.Context(), "WHERE app_id=?", id)
	if err != nil {
		f.t.Fatal(err)
	}
	if len(rows) != 1 {
		return jobRow{}
	}
	return rows[0]
}

// runAgain makes the only job of the App due and waits until its run is saved.
func (f *jobFixture) runAgain(id string) jobRow {
	f.t.Helper()
	before, _ := f.counts()
	row := f.row(id)
	row.schedule.ScheduledAt = time.Now().Add(-time.Hour).UTC().Format(jobTime)
	if err := f.store.updateJob(f.t.Context(), row); err != nil {
		f.t.Fatal(err)
	}
	f.service.Changed(Change{})
	f.until("another run", func() bool {
		runs, _ := f.counts()
		at, _ := f.row(id).next()
		return runs > before && at.After(time.Now())
	})
	return f.row(id)
}

const everyQuarter = `{"jobs":[{"name":"refresh","script":"jobs/refresh.mjs","everyMinutes":15}]}`

func TestJobWorksOnItsOwnAppWithKamisTools(t *testing.T) {
	f := newJobFixture(t, runNode)
	fetch, weather, _ := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"temperature":21}`) })
	f.options.Fetch = fetch
	long := strings.Repeat("ä", 100<<10) // More than a model gets to see at once.
	f.options.Tools = func(_ context.Context, job JobProcess) ([]agent.Tool, error) {
		return []agent.Tool{jobTool{"calendar", func() string { return job.App + long }}}, nil
	}
	f.options.Ask = askService(f.store, &scriptedAsk{answers: []modeldata.AssistantMessage{askAnswer(`{"value":["umbrella"]}`, 5, 2)}})
	other, own := newTestApp(t, f.store), newTestApp(t, f.store)
	if _, err := f.store.WriteRecords(t.Context(), other.ID, []RecordMutation{{ChangeID: "1", Operation: "put", Collection: "notes", ID: "a", Value: json.RawMessage(`{"text":"private"}`)}}); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.publish(own.ID, map[string]string{"kami.json": everyQuarter, "jobs/place.json": `{"name":"Lisbon"}`, "jobs/refresh.mjs": `
import { readFile } from 'node:fs/promises'
import { request } from 'node:http'
const place = JSON.parse(await readFile(new URL('place.json', import.meta.url)))
const weather = await (await kami.fetch('` + weather + `')).json()
const calendar = await kami.tools.call('calendar')
const [tip] = await kami.ask('What to take?', { type: 'array', items: { type: 'string' } })
const get = path => new Promise((resolve, reject) => request({ socketPath: process.env.KAMI_SOCKET, path, agent: false,
  headers: { 'X-Kami-Session': process.env.KAMI_SESSION } }, r => { r.resume(); resolve(r.statusCode) }).on('error', reject).end())
const other = '` + other.ID + `'
const foreign = []
for (const path of ['/v1/apps/' + other + '/records/notes', '/app/records/../../' + other + '/records/notes', '/app/records%2f..%2f..%2f' + other, '/app/export', '/app/ask-usage'])
  foreign.push(await get(path))
await kami.records.collection('today').put({ place: place.name, ...weather, calendar: calendar.length, own: calendar.startsWith('` + own.ID + `'), tip, foreign }, 'now')
await kami.records.collection('today').put({ place: 'Lisbon' }, 'now')
await kami.tile.set(weather.temperature + '° in ' + place.name)
`})
	f.until("the first run", func() bool { return f.row(own.ID).lastRun != "" })
	if row := f.row(own.ID); row.lastError != "" {
		t.Fatal(row.lastError)
	}
	if app, err := f.store.Get(t.Context(), own.ID); err != nil || app.Tile != "21° in Lisbon" {
		t.Fatalf("%q %v", app.Tile, err)
	}
	record, err := f.store.GetRecord(t.Context(), own.ID, "today", "now")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Place, Tip            string
		Temperature, Calendar int
		Own                   bool
		Foreign               []int
	}
	if err := json.Unmarshal(record.Value, &got); err != nil {
		t.Fatal(err)
	}
	if got.Place != "Lisbon" || got.Tip != "umbrella" || got.Temperature != 21 || got.Calendar != len(own.ID)+100<<10 || !got.Own || len(got.Foreign) != 5 {
		t.Fatalf("%s", record.Value)
	}
	for at, status := range got.Foreign {
		if status < 300 { // A redirect is the router cleaning the path; it leads out of /app/.
			t.Errorf("path %d answered %d", at, status)
		}
	}
	if record.Position != 1 {
		t.Errorf("a change that changes nothing was saved: position %d", record.Position)
	}
	if usage, err := f.store.AskUsage(t.Context(), own.ID); err != nil || usage.Total.Calls != 1 {
		t.Errorf("%+v %v", usage, err)
	}
	if folders, _ := filepath.Glob(filepath.Join(f.store.appRoot, own.ID, "job", "*")); len(folders) != 1 {
		t.Errorf("copies of the project: %v", folders)
	}
}

func TestMissedJobRunsOnceAfterARestart(t *testing.T) {
	hang := make(chan struct{})
	f := newJobFixture(t, func(ctx context.Context, _ JobProcess) error {
		select {
		case <-hang:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	app := newTestApp(t, f.store)
	f.start()
	f.publish(app.ID, map[string]string{"kami.json": everyQuarter, "jobs/refresh.mjs": ""})
	f.until("a first run", func() bool { runs, _ := f.counts(); return runs == 1 })

	// Kami stops in the middle of the run. That is no failure of the job.
	f.close()
	f.open()
	if row := f.row(app.ID); row.lastRun != "" || row.failingSince != "" {
		t.Fatalf("%+v", row)
	}
	close(hang)
	f.start()
	f.until("the run after the restart", func() bool { return f.row(app.ID).lastRun != "" })

	// Now it is off for three hours, which is twelve times.
	f.close()
	f.open()
	row := f.row(app.ID)
	row.schedule.ScheduledAt = time.Now().Add(-3 * time.Hour).UTC().Format(jobTime)
	if err := f.store.updateJob(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.until("the missed run", func() bool { runs, _ := f.counts(); return runs == 3 })
	f.until("the next time", func() bool { at, _ := f.row(app.ID).next(); return at.After(time.Now()) })
	time.Sleep(200 * time.Millisecond)
	if runs, reports := f.counts(); runs != 3 || reports != 0 {
		t.Fatalf("%d runs, %d reports", runs, reports)
	}
	if at, _ := f.row(app.ID).next(); time.Until(at) > 15*time.Minute {
		t.Fatal("the next time is", at)
	}

	// A new page keeps the time, a new time replaces it, and a removed job is gone.
	kept := f.row(app.ID).schedule.ScheduledAt
	f.publish(app.ID, map[string]string{"dist/index.html": "<h1>New</h1>"})
	time.Sleep(200 * time.Millisecond)
	if got := f.row(app.ID).schedule.ScheduledAt; got != kept {
		t.Fatal(got, kept)
	}
	f.publish(app.ID, map[string]string{"kami.json": `{"jobs":[{"name":"refresh","script":"jobs/refresh.mjs","cron":"0 7 * * *","timeZone":"Europe/Lisbon"}]}`})
	f.until("the new time", func() bool { return f.row(app.ID).schedule.Kind == "cron" })
	f.publish(app.ID, map[string]string{"kami.json": `{}`})
	f.until("no job", func() bool { return f.row(app.ID).name == "" })
	if runs, _ := f.counts(); runs != 3 {
		t.Fatalf("%d runs", runs)
	}
}

func TestFailingJobIsReportedOnceUntilItWorks(t *testing.T) {
	f := newJobFixture(t, runNode)
	f.unreported = true
	app := newTestApp(t, f.store)
	f.start()
	fails := map[string]string{"kami.json": everyQuarter, "jobs/refresh.mjs": `console.log('half way'); throw new Error('no such city')`}
	f.publish(app.ID, fails)
	f.until("the failure", func() bool { return f.row(app.ID).lastError != "" })
	first := f.row(app.ID)
	if !strings.Contains(first.lastError, "half way") || !strings.Contains(first.lastError, "no such city") {
		t.Fatal(first.lastError)
	}

	// The report could not be delivered, and still counts after a restart.
	f.close()
	f.unreported = false
	f.open()
	f.start()
	f.until("the report", func() bool { return f.row(app.ID).reported })
	f.runAgain(app.ID)
	f.runAgain(app.ID)
	if runs, reports := f.counts(); runs != 3 || reports != 1 {
		t.Fatalf("%d runs, %d reports", runs, reports)
	}
	if got := f.reports[0]; got.App != app.ID || got.Name != "refresh" || got.Since != first.failingSince || !strings.Contains(got.Error, "no such city") {
		t.Fatalf("%+v", got)
	}

	f.publish(app.ID, map[string]string{"jobs/refresh.mjs": ``})
	if row := f.runAgain(app.ID); row.lastError != "" || row.failingSince != "" {
		t.Fatalf("%+v", row)
	}
	f.publish(app.ID, fails)
	f.runAgain(app.ID)
	f.until("a report of the new failure", func() bool { _, reports := f.counts(); return reports == 2 })
}

func TestJobIsStoppedAfterItsTime(t *testing.T) {
	if jobPatience != 5*time.Minute {
		t.Error("a job may run for", jobPatience)
	}
	f := newJobFixture(t, runNode)
	f.limit = 2 * time.Second
	app := newTestApp(t, f.store)
	f.start()
	f.publish(app.ID, map[string]string{"kami.json": everyQuarter, "jobs/refresh.mjs": `setInterval(() => {}, 1000)`})
	f.until("the end", func() bool { return f.row(app.ID).reported })
	if row := f.row(app.ID); !strings.Contains(row.lastError, "still running after 2s") {
		t.Fatal(row.lastError)
	}
	f.service.mu.Lock()
	defer f.service.mu.Unlock()
	if len(f.service.sessions) != 0 {
		t.Error("its session still works")
	}
}

func TestWhatIsWrongInTheManifestIsReportedOnce(t *testing.T) {
	f := newJobFixture(t, func(context.Context, JobProcess) error { return nil })
	app := newTestApp(t, f.store)
	f.start()
	for at, test := range []struct{ manifest, name, problem string }{
		{`{"jobs":[{"name":"a","script":"jobs/none.mjs","everyMinutes":15}]}`, "a", "not in the published project"},
		{`{"jobs":[{"name":"a","script":"../a.mjs","everyMinutes":15}]}`, "a", "not in the published project"},
		{`{"jobs":[{"name":"a","script":"a.mjs"}]}`, "a", "everyMinutes or cron"},
		{`{"jobs":[{"name":"a","script":"a.mjs","cron":"0 7 * * *"}]}`, "a", "time_zone"},
		{`{"jobs":[{"name":"a","script":"a.mjs","everyMinutes":1},{"name":"a","script":"a.mjs","everyMinutes":2}]}`, "kami.json", `two jobs in kami.json are called "a"`},
		{`{"jobs":7}`, "kami.json", "cannot be read"},
	} {
		f.publish(app.ID, map[string]string{"kami.json": test.manifest, "a.mjs": ""})
		f.until(test.manifest, func() bool {
			row := f.row(app.ID)
			return row.name == test.name && row.reported && strings.Contains(row.lastError, test.problem)
		})
		f.publish(app.ID, map[string]string{"dist/index.html": fmt.Sprint("<h1>", at, "</h1>")})
	}
	time.Sleep(200 * time.Millisecond)
	if runs, reports := f.counts(); runs != 0 || reports != 6 {
		t.Fatalf("%d runs, %d reports: %+v", runs, reports, f.reports)
	}
	f.publish(app.ID, map[string]string{"kami.json": `{"jobs":[{"name":"a","script":"a.mjs","everyMinutes":15}]}`})
	f.until("the corrected job", func() bool { row := f.row(app.ID); return row.lastRun != "" && row.lastError == "" })
}

func TestMarketAppGetsNoJobsByItself(t *testing.T) {
	f := newJobFixture(t, func(context.Context, JobProcess) error { return nil })
	f.start()
	market := importApp(t, f.store, everyQuarter, map[string]string{"jobs/refresh.mjs": ""})
	own := newTestApp(t, f.store)
	f.publish(own.ID, map[string]string{"kami.json": everyQuarter, "jobs/refresh.mjs": ""})
	f.until("the job of the owner's app", func() bool { return f.row(own.ID).lastRun != "" })
	if row := f.row(market.ID); row.name != "" {
		t.Fatalf("%+v", row)
	}
	// Publishing it again on this computer does not change whose code it is.
	f.publish(market.ID, map[string]string{"dist/index.html": "<h1>Changed</h1>"})
	time.Sleep(200 * time.Millisecond)
	if runs, _ := f.counts(); runs != 1 || f.row(market.ID).name != "" {
		t.Fatalf("%d runs, %+v", runs, f.row(market.ID))
	}
}

func TestGrantStartsAndStopsTheJobsOfAMarketApp(t *testing.T) {
	stopped, finish := make(chan struct{}, 1), make(chan struct{})
	first := true
	f := newJobFixture(t, func(ctx context.Context, _ JobProcess) error {
		if !first { // An App's jobs run one at a time, so this needs no lock.
			return nil
		}
		first = false
		<-ctx.Done()
		stopped <- struct{}{}
		<-finish // Stopping a program takes a moment.
		return ctx.Err()
	})
	app := importApp(t, f.store, everyQuarter, map[string]string{"jobs/refresh.mjs": ""})
	f.start()
	planned := func() bool {
		f.service.mu.Lock()
		defer f.service.mu.Unlock()
		_, there := f.service.planned[app.ID]
		return there
	}
	f.until("the first plan", planned)
	if runs, _ := f.counts(); runs != 0 || f.row(app.ID).name != "" {
		t.Fatalf("%d runs without a grant", runs)
	}
	allowGrants(t, f.store, app.ID, Grants{AllowJobs: true})
	f.until("a run", func() bool { runs, _ := f.counts(); return runs == 1 })
	allowGrants(t, f.store, app.ID, Grants{})
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("the job still runs")
	}
	if f.row(app.ID).name != "" {
		t.Fatal("the job is still saved")
	}

	// Allowed again before the old run has ended. That one was no failure of the job.
	allowGrants(t, f.store, app.ID, Grants{AllowJobs: true})
	f.until("the new plan", func() bool { return f.row(app.ID).name != "" })
	close(finish)
	f.until("the new run", func() bool { runs, _ := f.counts(); return runs == 2 && f.row(app.ID).lastRun != "" })
	if row := f.row(app.ID); row.lastError != "" || row.failingSince != "" {
		t.Fatalf("%+v", row)
	}
	if _, reports := f.counts(); reports != 0 {
		t.Fatal("the end of a forbidden run was reported")
	}
}

func TestDeletingAnAppStopsItsJob(t *testing.T) {
	stopped := make(chan struct{})
	f := newJobFixture(t, func(ctx context.Context, _ JobProcess) error {
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	})
	app := newTestApp(t, f.store)
	f.start()
	f.publish(app.ID, map[string]string{"kami.json": everyQuarter, "jobs/refresh.mjs": ""})
	f.until("a run", func() bool { runs, _ := f.counts(); return runs == 1 })
	if err := f.store.Delete(t.Context(), app.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("the job still runs")
	}
	if f.row(app.ID).name != "" {
		t.Error("the job is still saved")
	}
	if _, reports := f.counts(); reports != 0 {
		t.Error("the end of a deleted app's job was reported")
	}
}
