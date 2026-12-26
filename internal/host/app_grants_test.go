package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"kami/harness/agent"
	"kami/internal/accountsettings"
	"kami/internal/approvals"
	"kami/internal/apps"
	"kami/internal/authorization"
	"kami/internal/connectors"
	"kami/internal/credentials"
	"kami/internal/mcpclient"
	mcpconfig "kami/mcp"
)

func (f *appFetchFixture) grant(app apps.App, grants string) apps.GrantsView {
	f.t.Helper()
	var view apps.GrantsView
	if err := json.Unmarshal([]byte(f.call("PUT", "/v1/apps/"+app.ID+"/grants", grants, 200)), &view); err != nil {
		f.t.Fatal(err)
	}
	return view
}

func TestAppGrantsLetAMarketAppAsk(t *testing.T) {
	f, endpoint, _ := newAppAskFixture(t)
	market, own := f.install(`{}`), f.own()
	path := "/v1/apps/" + market.ID + "/ask"
	f.call("POST", path, askMeals, 403)
	if view := f.grant(market, `{"allowAsk":true}`); !view.Market || !view.AllowAsk || view.AllowJobs {
		t.Fatalf("%+v", view)
	}
	f.call("POST", path, askMeals, 200)
	f.grant(market, `{"allowAsk":false}`)
	f.call("POST", path, askMeals, 403)

	f.call("POST", "/v1/apps/"+own.ID+"/ask", askMeals, 200) // It never needed a grant.
	if len(endpoint.requests) != 2 {
		t.Fatal(len(endpoint.requests))
	}

	// An app that only the account settings know as installed can get grants as well.
	if err := f.account.Update(t.Context(), func(d *accountsettings.Data) error {
		d.Apps = map[string]accountsettings.AppInstallation{"older": {AppID: own.ID}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.call("POST", "/v1/apps/"+own.ID+"/ask", askMeals, 403)
	if view := f.grant(own, `{"allowAsk":true}`); !view.Market {
		t.Fatalf("%+v", view)
	}
	f.call("POST", "/v1/apps/"+own.ID+"/ask", askMeals, 200)
}

// A change with a key waits for the owner once its address is allowed, so nothing here uses
// the network.
func TestAppGrantsLetAMarketAppFetchFromTheHomeNetwork(t *testing.T) {
	f := newAppFetchFixture(t, t.TempDir())
	market, own := f.install(`{"network":["https://weather.example"]}`), f.own()
	fetch := func(app apps.App, address string, want int) {
		t.Helper()
		origin := address[:strings.LastIndex(address, "/")]
		f.call("PUT", "/v1/apps/"+app.ID+"/fetch-keys/k", `{"address":"`+origin+`","header":"X-Api-Key","value":"synthetic"}`, 200)
		got := f.call("POST", "/v1/apps/"+app.ID+"/fetch", `{"url":"`+address+`","method":"POST","key":"k"}`, want)
		if want == 403 && !strings.Contains(got, apps.ErrFetchAddress.Error()) {
			t.Errorf("%s: %s", address, got)
		}
	}
	const lamp, metadata = "http://192.168.77.10:8123/lamp", "http://169.254.169.254/latest"
	fetch(market, lamp, 403)
	f.grant(market, `{"networkOrigins":["http://192.168.77.10:8123","http://169.254.169.254"]}`)
	fetch(market, lamp, 202)
	fetch(market, metadata, 403)
	fetch(market, "http://192.168.77.10:9000/lamp", 403)
	fetch(market, "http://192.168.77.11:8123/lamp", 403)
	fetch(f.install(`{}`), lamp, 403) // The grant is for one app.
	f.grant(market, `{}`)
	fetch(market, lamp, 403)

	fetch(own, lamp, 202)
	fetch(own, metadata, 403)
}

// connected is a home with real connections: Todoist by its web API, and tool servers.
type connected struct {
	*appJobsFixture
	desk    *approvals.Service
	servers *mcpclient.Manager
	reports chan approvals.Request

	mu      sync.Mutex
	changes []string
}

func (c *connected) changed(what string) {
	c.mu.Lock()
	c.changes = append(c.changes, what)
	c.mu.Unlock()
}
func (c *connected) made() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Sorted(slices.Values(c.changes))
}

// RoundTrip answers for Todoist, and lets requests to the local tool servers through.
func (c *connected) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "api.todoist.com" {
		return http.DefaultTransport.RoundTrip(r)
	}
	w := httptest.NewRecorder()
	switch {
	case r.Method != "GET":
		c.changed("todoist " + r.Method + " " + r.URL.Path)
		_, _ = io.WriteString(w, `{}`)
	case r.URL.Path == "/api/v1/user":
		_, _ = io.WriteString(w, `{"email":"me@example.com"}`)
	default:
		_, _ = io.WriteString(w, `{"results":[]}`)
	}
	response := w.Result()
	response.Request = r
	return response, nil
}

func (c *connected) toolServer(name string) string {
	server := sdk.NewServer(&sdk.Implementation{Name: name, Version: "1"}, nil)
	schema := map[string]any{"type": "object"}
	server.AddTool(&sdk.Tool{Name: "look", Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true}, InputSchema: schema}, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "seen in " + name}}}, nil
	})
	server.AddTool(&sdk.Tool{Name: "create", InputSchema: schema}, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		c.changed(name + " create")
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "created"}}}, nil
	})
	web := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil))
	c.t.Cleanup(web.Close)
	return web.URL
}

func newConnected(t *testing.T) *connected {
	t.Helper()
	fail := func(err error) {
		if err != nil {
			t.Helper()
			t.Fatal(err)
		}
	}
	c := &connected{appJobsFixture: newAppJobsFixture(t, shortFolder(t, ""), &openPrograms{}), reports: make(chan approvals.Request, 4)}
	folder := t.TempDir()
	keys, err := credentials.Open(filepath.Join(folder, credentials.Filename), credentials.Options{})
	fail(err)
	t.Cleanup(func() { _ = keys.Close() })
	c.desk, err = approvals.Open(approvals.Options{Path: filepath.Join(folder, "approvals.sqlite"), Report: func(_ context.Context, r approvals.Request) error {
		c.reports <- r
		return nil
	}})
	fail(err)
	signIns := authorization.New(keys)
	c.servers = mcpclient.NewManager(t.Context(), mcpclient.ManagerOptions{Authorization: signIns, Credentials: keys, Approvals: c.desk})
	t.Cleanup(func() { _ = c.servers.Close() })
	service, err := connectors.Open(context.Background(), connectors.Options{Path: filepath.Join(folder, "connectors.sqlite"), Credentials: keys, Authorization: signIns,
		MCP: c.servers, Transport: c, Approvals: c.desk, CallTool: c.servers.CallTool})
	fail(err)
	t.Cleanup(func() { _ = service.Close() })
	t.Cleanup(func() { _ = c.desk.Close(context.Background()) })
	fail(service.Start())
	fail(c.desk.Start())

	// The owner added two servers by hand. One has the name of an API connection.
	byHand := mcpconfig.Settings{Servers: map[string]mcpconfig.Server{}}
	for _, name := range []string{"todoist", "home"} {
		byHand.Servers[name] = mcpconfig.Server{Transport: "streamable-http", URL: c.toolServer(name)}
	}
	_, err = c.servers.Apply(t.Context(), byHand)
	fail(err)
	ask, write := connectors.Ask, connectors.Write
	_, err = service.Add(t.Context(), connectors.Input{Service: "todoist", Values: map[string]string{"token": "synthetic"}, Access: &ask})
	fail(err)
	for _, name := range []string{"notes", "diary"} {
		added, err := service.Add(t.Context(), connectors.Input{Service: "custom", Name: &name, URL: c.toolServer(name), Values: map[string]string{"token": "synthetic"}, Access: &write})
		fail(err)
		if added.ID != name {
			t.Fatal(added.ID)
		}
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		ready := 0
		for _, view := range c.servers.ListViews() {
			if view.Status.State == "connected" {
				ready++
			}
		}
		if ready == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the tool servers did not connect: %+v", c.servers.ListViews())
		}
	}
	c.host.connectors, c.host.mcp = service, c.servers
	return c
}

func (c *connected) installJob(script string) apps.App {
	c.t.Helper()
	folder := c.t.TempDir()
	for name, text := range map[string]string{
		"project/kami.json":        `{"jobs":[{"name":"refresh","script":"jobs/refresh.mjs","everyMinutes":1000}]}`,
		"project/jobs/refresh.mjs": script,
		"app/index.html":           "<h1>Tasks</h1>",
	} {
		path := filepath.Join(folder, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			c.t.Fatal(err)
		}
	}
	app, err := c.store.Import(c.t.Context(), "Tasks", "other", filepath.Join(folder, "project"), filepath.Join(folder, "app"), nil)
	if err != nil {
		c.t.Fatal(err)
	}
	return app
}

func (c *connected) planned(app apps.App, want int) {
	c.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		jobs, err := c.store.Jobs(c.t.Context(), app.ID)
		if err != nil {
			c.t.Fatal(err)
		}
		if len(jobs) == want {
			return
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("%d jobs, want %d", len(jobs), want)
		}
	}
}

// jobScript uses all that it can reach, and keeps what came of it.
const jobScript = `
const names = async () => (await kami.tools.list()).map(tool => tool.name).sort()
const use = async (name, args) => { try { return await kami.tools.call(name, args) } catch (error) { return 'refused: ' + error.message } }
const api = (method, path, body) => use('connected_api', { connection: 'todoist', method, url: 'https://api.todoist.com/api/v1/' + path, body, reason: 'It is done' })
const seen = { before: await names() }
seen.load = await use('mcp__notes__load_tools', { tools: ['look', 'create'] })
seen.after = await names()
seen.look = await use('mcp__notes__look')
seen.create = await use('mcp__notes__create')
seen.tasks = await api('GET', 'tasks')
seen.remove = await api('DELETE', 'tasks/1')
seen.label = await api('POST', 'labels', { name: 'home' }) // It can be undone.
for (const name of ['memory', 'session_search', 'app', 'present', 'mcp__home__look', 'mcp__todoist__look', 'mcp__diary__load_tools']) seen[name] = await use(name, {})
seen.resources = await use('list_mcp_resources', { server: 'home' })
await kami.records.collection('seen').put(seen, 'one')`

type jobSaw struct {
	Before, After                                       []string
	Load, Look, Create, Tasks, Remove, Label, Resources string
}

func (c *connected) saw(app apps.App) (jobSaw, map[string]any) {
	c.t.Helper()
	if job := c.ran(app); job.LastError != "" {
		c.t.Fatal(job.LastError)
	}
	record, err := c.store.GetRecord(c.t.Context(), app.ID, "seen", "one")
	if err != nil {
		c.t.Fatal(err)
	}
	var saw jobSaw
	var all map[string]any
	if err := errors.Join(json.Unmarshal(record.Value, &saw), json.Unmarshal(record.Value, &all)); err != nil {
		c.t.Fatal(err)
	}
	c.host.mu.Lock()
	defer c.host.mu.Unlock()
	if len(c.host.mcpScopes) != 0 {
		c.t.Error("the job ended, but its tool servers stay open:", c.host.mcpScopes)
	}
	return saw, all
}

func TestAppGrantsGiveAMarketJobOnlyItsConnections(t *testing.T) {
	c := newConnected(t)
	app := c.installJob(jobScript)
	own := c.publishJob(`await kami.records.collection('seen').put({ before: (await kami.tools.list()).map(tool => tool.name) }, 'one')`)
	for _, app := range []apps.App{app, own} { // Reading one that is just being made can fail.
		if _, err := c.store.ListRecords(t.Context(), app.ID, "seen", apps.RecordListOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	c.start()
	if saw, _ := c.saw(own); !slices.Equal(saw.Before, []string{"present"}) { // It has the tools of the owner's chat.
		t.Fatal(saw.Before)
	}
	c.planned(app, 0)

	c.grant(app, `{"allowJobs":true}`)
	if saw, _ := c.saw(app); len(saw.Before)+len(saw.After) != 0 || !strings.HasPrefix(saw.Tasks, "refused: ") {
		t.Fatalf("without a connection: %+v", saw)
	}
	again := func(grants string) (jobSaw, map[string]any) {
		t.Helper()
		c.grant(app, `{}`)
		c.planned(app, 0)
		c.grant(app, grants)
		return c.saw(app)
	}
	isolated := func(all map[string]any, saw jobSaw) {
		t.Helper()
		for _, name := range []string{"memory", "session_search", "app", "present", "mcp__home__look", "mcp__todoist__look", "mcp__diary__load_tools"} {
			if text, _ := all[name].(string); !strings.Contains(text, "is not available in this session") {
				t.Errorf("%s: %v", name, all[name])
			}
		}
		if !strings.HasPrefix(saw.Resources, "refused: ") {
			t.Errorf("resources of another server: %q", saw.Resources)
		}
	}
	accounts := []string{"connected_api", "connected_read", "connected_search"}
	resources := []string{"list_mcp_resource_templates", "list_mcp_resources"}
	before := slices.Concat(accounts, resources, []string{"mcp__notes__load_tools", "read_mcp_resource"})
	after := slices.Concat(accounts, resources, []string{"mcp__notes__create", "mcp__notes__load_tools", "mcp__notes__look", "read_mcp_resource"})

	// Only one kind of connection. The other is not there.
	if saw, all := again(`{"allowJobs":true,"connections":["todoist","gone"]}`); !slices.Equal(saw.Before, accounts) || !strings.Contains(saw.Tasks, "HTTP 200") || !strings.HasPrefix(saw.Load, "refused: ") {
		t.Errorf("API only: %+v", saw)
	} else {
		isolated(all, saw)
	}

	saw, all := again(`{"allowJobs":true,"connections":["todoist","notes"]}`)
	isolated(all, saw)
	if !slices.Equal(saw.Before, before) || !slices.Equal(saw.After, after) {
		t.Errorf("before=%v after=%v", saw.Before, saw.After)
	}
	if !strings.Contains(saw.Look, "seen in notes") || !strings.Contains(saw.Tasks, "HTTP 200") {
		t.Errorf("reading: %+v", saw)
	}
	for _, text := range []string{saw.Create, saw.Remove, saw.Label} {
		if !strings.HasPrefix(text, "refused: ") || !strings.Contains(text, "only look things up") {
			t.Errorf("a change without the grant: %q", text)
		}
	}
	if waiting, err := c.desk.Waiting(); err != nil || len(waiting) != 0 {
		t.Fatal(waiting, err)
	}

	saw, all = again(`{"allowJobs":true,"connections":["todoist","notes"],"allowConnectionWrites":true}`)
	isolated(all, saw)
	if !strings.Contains(saw.Create, approvals.WaitText) || !strings.Contains(saw.Remove, approvals.WaitText) || !strings.Contains(saw.Label, approvals.WaitText) || len(c.made()) != 0 {
		t.Fatalf("the changes do not wait: %+v made=%v", saw, c.made())
	}
	// The job has ended, and its session is closed. The owner answers now.
	waiting, err := c.desk.Waiting()
	if err != nil || len(waiting) != 3 {
		t.Fatal(waiting, err)
	}
	for _, r := range waiting {
		if r.Chat != apps.ChatOf(app.ID) || r.Task != "app-"+app.ID || !slices.Contains([]string{"todoist", "notes"}, r.Connection) {
			t.Errorf("%+v", r)
		}
		if _, err := c.desk.Answer(r.ID, r.Hash, true); err != nil {
			t.Fatal(err)
		}
	}
	for range waiting {
		select {
		case r := <-c.reports:
			if r.State != approvals.Done || r.Chat != apps.ChatOf(app.ID) {
				t.Errorf("%+v", r)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("no outcome")
		}
	}
	if got := c.made(); !slices.Equal(got, []string{"notes create", "todoist DELETE /api/v1/tasks/1", "todoist POST /api/v1/labels"}) {
		t.Error(got)
	}
}

func TestAppGrantsCountDuringARun(t *testing.T) {
	c := newConnected(t)
	app := c.installJob("")
	job := apps.JobProcess{App: app.ID, Name: "refresh", Session: "synthetic-session", Temporary: t.TempDir()}
	tool := func(name string) agent.Tool {
		t.Helper()
		list, err := c.host.kamiTools(t.Context(), job)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range list {
			if tool.Spec().Name == name {
				return tool
			}
		}
		return nil
	}
	c.grant(app, `{"connections":["notes","todoist"],"allowConnectionWrites":true}`)
	if _, err := tool("mcp__notes__load_tools").Execute(t.Context(), json.RawMessage(`{"tools":["look","create"]}`)); err != nil {
		t.Fatal(err)
	}
	look, create, none := tool("mcp__notes__look"), tool("mcp__notes__create"), json.RawMessage(`{}`)
	if text, err := create.Execute(t.Context(), none); err != nil || text != approvals.WaitText {
		t.Fatal(text, err)
	}

	c.grant(app, `{"connections":["notes","todoist"]}`)
	if text, err := create.Execute(t.Context(), none); err == nil {
		t.Error("a change after the owner took that back:", text)
	}
	if text, err := look.Execute(t.Context(), none); err != nil || text != "seen in notes" {
		t.Error(text, err)
	}

	c.grant(app, `{"connections":["todoist"]}`)
	if text, err := look.Execute(t.Context(), none); err == nil {
		t.Error("a connection after the owner took it back:", text)
	}
	if tool("mcp__notes__look") != nil || tool("list_mcp_resources") != nil || tool("connected_api") == nil {
		t.Error("the list of tools does not follow the grants")
	}
	c.grant(app, `{}`)
	if tool("connected_api") != nil {
		t.Error("a tool without any connection")
	}
	if waiting, err := c.desk.Waiting(); err != nil || len(waiting) != 1 || len(c.made()) != 0 {
		t.Error(waiting, err, c.made())
	}
}
