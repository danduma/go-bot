package host

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/extensions/catalog"
	"kami/internal/accountsettings"
	"kami/internal/plugins"
	"kami/plugin"
)

type lifecycleFixture struct {
	manager                                              *hostPluginSettings
	directory, dependency, block, started, fail, counter string
}

func newLifecycleFixture(t *testing.T) *lifecycleFixture {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("requires Node")
	}
	if _, err = exec.LookPath("pnpm"); err != nil {
		t.Skip("requires pnpm")
	}
	main, _ := filepath.Abs("../../extensions/cordis/src/main.mjs")
	if _, err = os.Stat(filepath.Join(filepath.Dir(main), "../node_modules/@deepseek-ai/cordis/package.json")); err != nil {
		t.Skip("install Cordis dependencies")
	}
	directory := t.TempDir()
	runtime, err := plugins.NewManager(t.Context(), plugins.ManagerConfig{Directory: filepath.Join(directory, "plugins"), Runtime: plugins.RuntimeConfig{Node: node, Main: main, Workspace: directory}, PackageMain: filepath.Join(filepath.Dir(main), "package-main.mjs")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	account, _ := hostTestAccount(t)
	f := &lifecycleFixture{manager: &hostPluginSettings{store: account, runtime: runtime}, directory: directory, dependency: filepath.Join(directory, "external-cli"), block: filepath.Join(directory, "block"), started: filepath.Join(directory, "started"), fail: filepath.Join(directory, "fail"), counter: filepath.Join(directory, "calls")}
	f.manager.entries = []catalog.Entry{f.release(t, "1.0.0")}
	return f
}

func (f *lifecycleFixture) release(t *testing.T, version string) catalog.Entry {
	t.Helper()
	source := filepath.Join(f.directory, "source-"+version)
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	paths, _ := json.Marshal([]string{f.dependency, f.block, f.started, f.fail, f.counter})
	scripts := map[string]string{"postinstall": "node install.mjs", "kami:check": "node check.mjs"}
	manifest, _ := json.Marshal(map[string]any{"name": "@fixture/local", "version": version, "type": "module", "exports": "./index.mjs", "kami": map[string]string{"api": "1"}, "scripts": scripts})
	files := map[string]string{
		"package.json": string(manifest),
		"index.mjs":    `import fs from 'node:fs';export const inject=['host'];export async function apply(ctx){if(fs.existsSync(` + fmt.Sprintf("%q", filepath.Join(f.directory, "activation-failed")) + `))throw new Error('remote authorization unavailable');if(fs.existsSync(` + fmt.Sprintf("%q", filepath.Join(f.directory, "activation-hangs")) + `)){fs.writeFileSync(` + fmt.Sprintf("%q", filepath.Join(f.directory, "activation-started")) + `,'');await new Promise(()=>{})}await ctx.host.tools.register({name:'ping',description:'Local',inputSchema:{type:'object'},async execute(){return{content:[{type:'text',text:'ready'}]}}})}`,
		"install.mjs":  `import fs from 'node:fs';const[dependency,block,started,fail,counter]=` + string(paths) + `;fs.appendFileSync(counter,'install\n');fs.writeFileSync(started,'');while(fs.existsSync(block))await new Promise(r=>setTimeout(r,10));if(fs.existsSync(fail))throw new Error('intentional install failure');fs.writeFileSync(dependency,'ready');`,
		"check.mjs":    `import fs from 'node:fs';const[dependency]=` + string(paths) + `;if(!fs.existsSync(dependency)||fs.readFileSync(dependency,'utf8')!=='ready')throw new Error('local dependency missing');`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(source, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return catalog.Entry{CatalogEntry: plugin.CatalogEntry{ID: "local", Package: "@fixture/local", Version: version, Name: "Local"}, Source: plugin.Source{Type: "directory", Spec: source}, Builds: []string{"@fixture/local"}}
}

func (f *lifecycleFixture) request(method, path, body string) *httptest.ResponseRecorder {
	out := httptest.NewRecorder()
	f.manager.pluginsHTTP(out, httptest.NewRequest(method, path, strings.NewReader(body)))
	return out
}

func (f *lifecycleFixture) call(t *testing.T, method, suffix, body string, want int) plugin.View {
	t.Helper()
	out := f.request(method, plugin.SettingsPath+suffix, body)
	if out.Code != want {
		t.Fatalf("%s %s: %d %s", method, suffix, out.Code, out.Body.String())
	}
	var view plugin.View
	_ = json.Unmarshal(out.Body.Bytes(), &view)
	return view
}

func waitLifecycleFile(t *testing.T, name string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(name); err == nil {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for", name)
}

func (f *lifecycleFixture) assertInstallingWithoutRecord(t *testing.T) {
	t.Helper()
	if _, exists := f.manager.store.Snapshot().Plugins.Packages["@fixture/local"]; exists {
		t.Fatal("account contains an unsuccessful installation")
	}
	view := f.call(t, "GET", "", "", 200)
	if len(view.Settings.Packages) != 0 || len(view.Status.Instances) != 1 || view.Status.Instances[0].State != "installing" {
		t.Fatalf("background progress missing without account record: %+v", view)
	}
}

func TestPluginSuccessfulRecordsAndSingleBackgroundRecovery(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			f := newLifecycleFixture(t)
			_ = os.WriteFile(f.block, nil, 0600)
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- f.request("POST", plugin.SettingsPath+"/packages", `{"pluginId":"local"}`) }()
			waitLifecycleFile(t, f.started)
			f.assertInstallingWithoutRecord(t)
			_ = os.Remove(f.block)
			if out := <-done; out.Code != 200 {
				t.Fatalf("installation: %d %s", out.Code, out.Body.String())
			}
			path := "/packages/" + url.PathEscape("@fixture/local")
			if enabled {
				f.call(t, "PUT", path, `{"enabled":true}`, 200)
			}
			next := f.release(t, "2.0.0")
			f.manager.entries = []catalog.Entry{next}
			_ = os.Remove(f.dependency)
			_ = os.Remove(f.started)
			_ = os.WriteFile(f.block, nil, 0600)
			restored := make(chan error, 1)
			go func() { restored <- f.manager.restore(t.Context()) }()
			waitLifecycleFile(t, f.started)
			f.assertInstallingWithoutRecord(t)
			_ = os.Remove(f.block)
			if err := <-restored; err != nil {
				t.Fatal(err)
			}
			saved := f.manager.store.Snapshot().Plugins.Packages["@fixture/local"]
			if saved.Version != "2.0.0" || saved.Enabled != enabled {
				t.Fatalf("did not recover latest version and previous preference: %+v", saved)
			}
			tools, err := f.manager.runtime.Tools(t.Context(), "session")
			if err != nil || (enabled && len(tools) != 1) || (!enabled && len(tools) != 0) {
				t.Fatalf("activation mismatch: %v %v", tools, err)
			}
			calls, _ := os.ReadFile(f.counter)
			if err := f.manager.restore(t.Context()); err != nil {
				t.Fatal(err)
			}
			after, _ := os.ReadFile(f.counter)
			if string(after) != string(calls) {
				t.Fatal("healthy restart reinstalled dependencies")
			}

			_ = os.Remove(f.dependency)
			_ = os.WriteFile(f.fail, nil, 0600)
			if err := f.manager.restore(t.Context()); err == nil {
				t.Fatal("intentional install failure disappeared")
			}
			if len(f.manager.store.Snapshot().Plugins.Packages) != 0 {
				t.Fatal("failed restore retained account record")
			}
			calls, _ = os.ReadFile(f.counter)
			if err := f.manager.restore(t.Context()); err != nil {
				t.Fatal(err)
			}
			after, _ = os.ReadFile(f.counter)
			if string(after) != string(calls) {
				t.Fatal("failed restore retried without user request")
			}
			view := f.call(t, "GET", "", "", 200)
			if len(view.Settings.Packages) != 0 || len(view.Status.Instances) != 0 || len(view.Status.Packages) != 0 {
				t.Fatalf("residual files were presented as installed: %+v", view)
			}

			_ = os.Remove(f.fail)
			f.call(t, "POST", "/packages", `{"pluginId":"local"}`, 200)
			if f.manager.store.Snapshot().Plugins.Packages["@fixture/local"].Enabled {
				t.Fatal("manual retry restored obsolete automatic enablement")
			}
			f.call(t, "DELETE", path, "", 200)
			if len(f.manager.store.Snapshot().Plugins.Packages) != 0 {
				t.Fatal("successful uninstall retained record")
			}
		})
	}
}

func TestPluginFirstInstallFailureAndUninstallFailureCommitOrder(t *testing.T) {
	f := newLifecycleFixture(t)
	_ = os.WriteFile(f.fail, nil, 0600)
	f.call(t, "POST", "/packages", `{"pluginId":"local"}`, 502)
	if len(f.manager.store.Snapshot().Plugins.Packages) != 0 {
		t.Fatal("failed first install was recorded")
	}
	_ = os.Remove(f.fail)
	f.call(t, "POST", "/packages", `{"pluginId":"local"}`, 200)
	config := filepath.Join(f.directory, "plugins", "profile", "pnpm-workspace.yaml")
	prior, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(config, []byte("packages: [\n"), 0600)
	f.call(t, "DELETE", "/packages/"+url.PathEscape("@fixture/local"), "", 502)
	if len(f.manager.store.Snapshot().Plugins.Packages) != 1 {
		t.Fatal("failed uninstall deleted durable record")
	}
	_ = os.WriteFile(config, prior, 0600)
}

func TestPluginActivationFailureKeepsInstallationAndCanRetry(t *testing.T) {
	f := newLifecycleFixture(t)
	f.call(t, "POST", "/packages", `{"pluginId":"local"}`, 200)
	path := "/packages/" + url.PathEscape("@fixture/local")
	f.call(t, "PUT", path, `{"enabled":true}`, 200)
	marker := filepath.Join(f.directory, "activation-failed")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	// A new Host runtime restores saved enabled state, but business activation
	// can fail independently of the local package/dependency check.
	if err := f.manager.runtime.Suspend(t.Context()); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(f.counter)
	if err := f.manager.restore(t.Context()); err == nil {
		t.Fatal("activation failure disappeared")
	}
	selection, exists := f.manager.store.Snapshot().Plugins.Packages["@fixture/local"]
	if !exists || !selection.Enabled {
		t.Fatal("business failure discarded the installed selection")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	view := f.call(t, "PUT", path, `{"enabled":true}`, 200)
	if len(view.Status.Instances) != 1 || view.Status.Instances[0].State != "ready" {
		t.Fatalf("explicit enable did not retry activation: %+v", view.Status)
	}
	after, _ := os.ReadFile(f.counter)
	if string(after) != string(calls) {
		t.Fatal("business failure reinstalled local dependencies")
	}
}

func TestPluginUpdateFinishesAfterTheBrowserLeaves(t *testing.T) {
	f := newLifecycleFixture(t)
	path := "/packages/" + url.PathEscape("@fixture/local")
	f.call(t, "POST", "/packages", `{"pluginId":"local"}`, 200)
	f.call(t, "PUT", path, `{"enabled":true}`, 200)
	f.manager.entries = []catalog.Entry{f.release(t, "2.0.0")}
	_ = os.Remove(f.started)
	_ = os.WriteFile(f.block, nil, 0600)
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		request := httptest.NewRequest("POST", plugin.SettingsPath+path+"/update", strings.NewReader(`{"pluginId":"local"}`))
		f.manager.pluginsHTTP(httptest.NewRecorder(), request.WithContext(ctx))
	}()
	waitLifecycleFile(t, f.started)
	leave()
	time.Sleep(50 * time.Millisecond)
	_ = os.Remove(f.block)
	<-done
	if saved := f.manager.store.Snapshot().Plugins.Packages["@fixture/local"]; saved.Version != "2.0.0" || !saved.Enabled {
		t.Fatalf("update was abandoned: %+v", saved)
	}
	if tools, err := f.manager.runtime.Tools(t.Context(), "session"); err != nil || len(tools) != 1 {
		t.Fatalf("plugins stayed down: %v %v", tools, err)
	}
}

func TestPluginThatNeverStartsCanBeRestartedAndDisabled(t *testing.T) {
	for _, action := range []string{"restart", "disable"} {
		t.Run(action, func(t *testing.T) {
			f := newLifecycleFixture(t)
			path := "/packages/" + url.PathEscape("@fixture/local")
			f.call(t, "POST", "/packages", `{"pluginId":"local"}`, 200)
			f.call(t, "PUT", path, `{"enabled":true}`, 200)
			if err := f.manager.runtime.Suspend(t.Context()); err != nil {
				t.Fatal(err)
			}
			hangs := filepath.Join(f.directory, "activation-hangs")
			_ = os.WriteFile(hangs, nil, 0600)
			restored := make(chan error, 1)
			go func() { restored <- f.manager.restore(t.Context()) }()
			waitLifecycleFile(t, filepath.Join(f.directory, "activation-started"))
			want := 0
			if action == "restart" {
				_ = os.Remove(hangs)
				want = 1
				out := httptest.NewRecorder()
				f.manager.restartPluginsHTTP(out, httptest.NewRequest("POST", "/restart", nil))
				if out.Code != 200 {
					t.Fatalf("restart: %d %s", out.Code, out.Body)
				}
			} else {
				f.call(t, "PUT", path, `{"enabled":false}`, 200)
			}
			if err := <-restored; err == nil {
				t.Fatal("the interrupted start reported success")
			}
			if tools, err := f.manager.runtime.Tools(t.Context(), "session"); err != nil || len(tools) != want {
				t.Fatalf("tools after %s: %v %v", action, tools, err)
			}
		})
	}
}

func TestInstalledPluginsStartWithoutTheCatalog(t *testing.T) {
	f := newLifecycleFixture(t)
	f.call(t, "POST", "/packages", `{"pluginId":"local"}`, 200)
	f.call(t, "PUT", "/packages/"+url.PathEscape("@fixture/local"), `{"enabled":true}`, 200)
	if err := f.manager.runtime.Suspend(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.manager.entries = []catalog.Entry{}
	if complete, err := f.manager.restoreInstalled(t.Context()); err != nil || !complete {
		t.Fatal(complete, err)
	}
	if tools, err := f.manager.runtime.Tools(t.Context(), "session"); err != nil || len(tools) != 1 {
		t.Fatalf("the plugin did not start: %v %v", tools, err)
	}
	// One that has to be installed again waits for the catalog and keeps its record.
	_ = os.Remove(f.dependency)
	if complete, err := f.manager.restoreInstalled(t.Context()); err != nil || complete {
		t.Fatal(complete, err)
	}
	if len(f.manager.store.Snapshot().Plugins.Packages) != 1 {
		t.Fatal("the record was removed")
	}
}

// offline is a Host that restarted and has not reached the catalog yet.
func (f *lifecycleFixture) offline(t *testing.T) {
	t.Helper()
	if err := f.manager.runtime.Suspend(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.manager.entries, f.manager.market = nil, catalog.NewRemote("")
}

func TestInstalledPluginsAreManagedWithoutTheCatalog(t *testing.T) {
	const name, unavailable = "@fixture/local", "plugin_catalog_unavailable"
	f := newLifecycleFixture(t)
	path := "/packages/" + url.PathEscape(name)
	f.call(t, "POST", "/packages", `{"pluginId":"local"}`, 200)
	f.call(t, "PUT", path, `{"enabled":true}`, 200)
	// A second selection whose files are gone must not block the first.
	if err := f.manager.store.Update(t.Context(), func(d *accountsettings.Data) error {
		d.Plugins.Packages["@fixture/gone"] = plugin.PackageSelection{CatalogID: "gone", Version: "1.0.0", Enabled: true}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.offline(t)
	tools := func(want int) {
		t.Helper()
		if tools, err := f.manager.runtime.Tools(t.Context(), "session"); err != nil || len(tools) != want {
			t.Fatalf("tools: %v %v", tools, err)
		}
	}

	view := f.call(t, "GET", "", "", 200)
	if len(view.Settings.Packages) != 2 || len(view.Status.Packages) != 1 || view.CatalogError != unavailable {
		t.Fatalf("installed view: %+v", view)
	}
	f.call(t, "PUT", path, `{"enabled":true}`, 200)
	tools(1)
	view = f.call(t, "PUT", path, `{"enabled":false}`, 200)
	if view.Settings.Packages[name].Enabled || view.CatalogError != unavailable {
		t.Fatalf("disabled view: %+v", view)
	}
	tools(0)

	// Fetching a package still needs the catalog.
	for _, request := range [][3]string{
		{"POST", "/packages", `{"pluginId":"other"}`},
		{"POST", path + "/update", `{"pluginId":"local"}`},
		{"PUT", "/packages/" + url.PathEscape("@fixture/gone"), `{"enabled":true}`},
	} {
		out := f.request(request[0], plugin.SettingsPath+request[1], request[2])
		if out.Code != 503 || !strings.Contains(out.Body.String(), unavailable) {
			t.Fatalf("%s %s: %d %s", request[0], request[1], out.Code, out.Body)
		}
	}
	if len(f.manager.store.Snapshot().Plugins.Packages) != 2 {
		t.Fatal("a refused repair removed the selection")
	}

	f.call(t, "DELETE", path, "", 200)
	if installed, err := f.manager.runtime.InstalledPackages(t.Context()); err != nil || len(installed) != 0 {
		t.Fatal("the package files remain", installed, err)
	}
	view = f.call(t, "PUT", "/packages/"+url.PathEscape("@fixture/gone"), `{"enabled":false}`, 200)
	if len(view.Settings.Packages) != 1 || view.Settings.Packages["@fixture/gone"].Enabled {
		t.Fatalf("saved selections: %+v", view.Settings)
	}
}

func TestPluginWithMissingFilesIsRemovedWithoutTheCatalog(t *testing.T) {
	f := newLifecycleFixture(t)
	path := "/packages/" + url.PathEscape("@fixture/local")
	f.call(t, "POST", "/packages", `{"pluginId":"local"}`, 200)
	f.offline(t)
	if err := os.RemoveAll(filepath.Join(f.directory, "plugins", "profile", "node_modules", "@fixture", "local")); err != nil {
		t.Fatal(err)
	}
	f.call(t, "PUT", path, `{"enabled":true}`, 503)
	f.call(t, "DELETE", path, "", 200)
	if len(f.manager.store.Snapshot().Plugins.Packages) != 0 {
		t.Fatal("removal kept the record")
	}
	// The client reloads after a removal, so the empty view has to load too.
	view := f.call(t, "GET", "", "", 200)
	if len(view.Settings.Packages) != 0 || len(view.Catalog) != 0 || view.CatalogError != pluginCatalogUnavailable {
		t.Fatalf("view after removing the last plugin: %+v", view)
	}
}

func TestRestartWithoutTheCatalogKeepsABrokenPlugin(t *testing.T) {
	f := newLifecycleFixture(t)
	f.call(t, "POST", "/packages", `{"pluginId":"local"}`, 200)
	f.call(t, "PUT", "/packages/"+url.PathEscape("@fixture/local"), `{"enabled":true}`, 200)
	f.offline(t)
	restart := func(want int) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		f.manager.restartPluginsHTTP(out, httptest.NewRequest("POST", "/restart", nil))
		if out.Code != want {
			t.Fatalf("restart: %d %s", out.Code, out.Body)
		}
		return out
	}
	restart(200)
	_ = os.Remove(f.dependency)
	if out := restart(502); !strings.Contains(out.Body.String(), "plugin_catalog_unavailable") {
		t.Fatal(out.Body)
	}
	if saved := f.manager.store.Snapshot().Plugins.Packages["@fixture/local"]; !saved.Enabled {
		t.Fatalf("a failed repair dropped the selection: %+v", saved)
	}
}
