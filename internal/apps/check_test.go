package apps

import (
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// checkedStore looks at every build in the Chromium of this computer, without a sandbox
// around it. The Host adds that; see internal/host/app_check.go.
func checkedStore(t *testing.T) *Store {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("needs Node")
	}
	browser := ""
	for _, path := range []string{os.Getenv("AGENT_BROWSER_EXECUTABLE_PATH"), "/usr/bin/chromium", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"} {
		if _, err := os.Stat(path); err == nil {
			browser = path
			break
		}
	}
	if browser == "" {
		t.Skip("needs Chromium; name it in AGENT_BROWSER_EXECUTABLE_PATH")
	}
	sdk, _ := filepath.Abs("../../build/apps/sdk")
	s, _ := testStore(t)
	s.Look = func(ctx context.Context, look LookProcess) ([]byte, error) {
		command := exec.CommandContext(ctx, node, look.Script, look.Address, sdk, browser)
		command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + look.Temporary, "TMPDIR=" + look.Temporary, "KAMI_APP=" + look.App}
		command.Stderr = os.Stderr
		return command.Output()
	}
	return s
}

// writeBuild puts a build into the App's project, as dist.
func writeBuild(t *testing.T, app App, files map[string]string) {
	t.Helper()
	dist := filepath.Join(app.ProjectPath, "dist")
	if err := os.RemoveAll(dist); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		path := filepath.Join(dist, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
}

const workingPage = `<!doctype html><html><head><link rel="stylesheet" href="./app.css"></head><body><h1>Trips</h1><p id="said"></p><script type="module" src="./app.js"></script></body></html>`

func TestABrokenBuildNeverReplacesAWorkingApp(t *testing.T) {
	s := checkedStore(t)
	app, err := s.Create(t.Context(), "Trips", "travel")
	if err != nil {
		t.Fatal(err)
	}
	working := map[string]string{"index.html": workingPage, "app.css": "h1{color:teal}", "app.js": "document.querySelector('#said').textContent='Lisbon'"}
	writeBuild(t, app, working)
	live, err := s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist")
	if err != nil {
		t.Fatal(err)
	}
	for _, broken := range []struct {
		name  string
		files map[string]string
		wants []string
	}{
		{"throws", map[string]string{"index.html": workingPage, "app.css": "", "app.js": "const trip=undefined;\ntrip.city()"}, []string{"Light and dark: TypeError", "app.js:2"}},
		{"rejects", map[string]string{"index.html": workingPage, "app.css": "", "app.js": "await null; Promise.reject(new Error('no rates'))"}, []string{"no rates"}},
		{"only dark", map[string]string{"index.html": workingPage, "app.css": "", "app.js": "if(kami.environment.dark&&matchMedia('(prefers-color-scheme: dark)').matches)throw new Error('no dark colours')"}, []string{"Dark: Error: no dark colours"}},
		{"blank", map[string]string{"index.html": `<!doctype html><html><body><div id="root"></div></body></html>`}, []string{"Light and dark: the page stays blank"}},
		{"script missing", map[string]string{"index.html": workingPage, "app.css": ""}, []string{"not in the build: app.js"}},
		{"picture missing", map[string]string{"index.html": `<h1>Map</h1><img src="./img/map.png">`}, []string{"not in the build: img/map.png"}},
		{"addresses from the root", map[string]string{"index.html": `<h1>Map</h1><script src="/assets/index.js"></script>`, "assets/index.js": ""}, []string{"/assets/index.js", "relative"}},
		{"picture from the root", map[string]string{"index.html": `<h1>Map</h1><img src="/map.svg">`, "map.svg": "<svg/>"}, []string{"/map.svg", "relative"}},
		{"outside script", map[string]string{"index.html": `<h1>Map</h1><script src="https://cdn.example/three.js"></script>`}, []string{"https://cdn.example/three.js"}},
		{"never loads", map[string]string{"index.html": `<h1>Map</h1><script>for(;;);</script>`}, []string{"did not finish loading"}},
	} {
		t.Run(broken.name, func(t *testing.T) {
			live, err := s.Get(t.Context(), app.ID) // So that one failure is not blamed on the next cases.
			if err != nil {
				t.Fatal(err)
			}
			writeBuild(t, app, broken.files)
			_, err = s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist")
			var refused *RefusedBuild
			if !errors.As(err, &refused) {
				t.Fatalf("published, or failed in another way: %v", err)
			}
			for _, want := range broken.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q is not in: %s", want, err)
				}
			}
			if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "data:text/javascript") {
				t.Errorf("addresses of the check: %s", err)
			}
			if broken.name != "never loads" && len(refused.Pictures) != 2 {
				t.Errorf("pictures: %v", refused.Pictures)
			}
			for _, path := range refused.Pictures {
				f, openErr := os.Open(path)
				if openErr != nil {
					t.Fatal(openErr)
				}
				picture, decodeErr := png.Decode(f)
				f.Close()
				if decodeErr != nil || picture.Bounds().Dx() != 390 || picture.Bounds().Dy() != 844 || !strings.Contains(err.Error(), path) {
					t.Errorf("%s: %v", path, decodeErr)
				}
			}
			if now, err := s.Get(t.Context(), app.ID); err != nil || now.Build != live.Build {
				t.Fatalf("live is %q and was %q: %v", now.Build, live.Build, err)
			}
			if page, err := s.Application(t.Context(), app.ID); err != nil || !strings.Contains(page.HTML, "Trips") {
				t.Fatal(err)
			}
		})
	}

	working["app.js"] = "document.querySelector('#said').textContent='Porto'"
	writeBuild(t, app, working)
	next, err := s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist")
	if err != nil || next.Build == live.Build {
		t.Fatalf("the repaired app was not published: %v", err)
	}
	index, err := s.index(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	source, err := s.sourceFiles(app.ID, index.Builds[0].Source)
	if err != nil || slices.ContainsFunc(source, func(file sourceFile) bool { return strings.HasSuffix(file.Path, ".png") }) {
		t.Fatalf("pictures of the check became part of the project: %v %v", source, err)
	}
}

func TestABrokenUpdateKeepsTheInstalledApp(t *testing.T) {
	s := checkedStore(t)
	app, err := s.Create(t.Context(), "Trips", "travel")
	if err != nil {
		t.Fatal(err)
	}
	writeBuild(t, app, map[string]string{"index.html": "<h1>First</h1>"})
	live, err := s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist")
	if err != nil {
		t.Fatal(err)
	}
	project, build := t.TempDir(), t.TempDir()
	if err := errors.Join(os.WriteFile(filepath.Join(project, "new.txt"), nil, 0o600), os.WriteFile(filepath.Join(build, "index.html"), []byte("<h1>Second</h1><script>missing()</script>"), 0o600)); err != nil {
		t.Fatal(err)
	}
	var refused *RefusedBuild
	if _, err := s.Replace(t.Context(), app.ID, project, build, nil); !errors.As(err, &refused) || !strings.Contains(err.Error(), "missing is not defined") {
		t.Fatal(err)
	}
	if now, err := s.Get(t.Context(), app.ID); err != nil || now.Build != live.Build {
		t.Fatal(now, err)
	}
	if _, err := os.Stat(filepath.Join(app.ProjectPath, "new.txt")); err == nil {
		t.Fatal("the source was replaced")
	}
	if err := os.WriteFile(filepath.Join(build, "index.html"), []byte("<h1>Second</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if now, err := s.Replace(t.Context(), app.ID, project, build, nil); err != nil || now.Build == live.Build {
		t.Fatal(now, err)
	}
}

// What an app may do when it opens must not count as broken.
func TestWorkingBuildsAreNotRefused(t *testing.T) {
	s := checkedStore(t)
	for name, files := range map[string]map[string]string{
		"its own files, a worker and WebGL": {
			"index.html": workingPage, "app.css": "@import './more.css';", "more.css": "h1{color:teal}", "data/cities.json": `["Lisbon"]`,
			"worker.js": "postMessage(7)",
			"app.js": `const cities=await(await fetch('./data/cities.json')).json()
const seven=await new Promise((ok,no)=>{const blob=new Blob(["importScripts('"+new URL('./worker.js',document.baseURI)+"')"],{type:'text/javascript'});const w=new Worker(URL.createObjectURL(blob));w.onmessage=e=>ok(e.data);w.onerror=()=>no(new Error('worker'))})
const canvas=document.createElement('canvas');if(!canvas.getContext('webgl2'))throw new Error('no WebGL')
document.querySelector('#said').textContent=cities[0]+seven`},
		"Kami's own controls and line":                        {"index.html": workingPage, "app.css": "", "app.js": `kami.ui.setTitle('Trips');kami.ui.setButtons([{id:'add',label:'Add',onPress(){}}]);kami.ui.onBack(()=>false);await kami.tile.set('3 left');kami.ui.confirm('Sure?')`},
		"a request that waits, with nothing to see before it": {"index.html": `<body><script>kami.fetch('https://weather.example/today').then(r=>r.json()).then(v=>{document.body.textContent=v.now})</script></body>`},
		"an empty drawing":                                    {"index.html": `<body style="margin:0"><canvas width="390" height="844"></canvas></body>`},
		"words that come after a second":                      {"index.html": `<body><script>setTimeout(()=>{document.body.textContent='Here'},2500)</script></body>`},
		"one theme from the first script on":                  {"index.html": `<h1>Theme</h1><script>if(kami.environment.dark!==matchMedia('(prefers-color-scheme: dark)').matches)throw new Error('two themes')</script>`},
		"an aborted request that nobody uses":                 {"index.html": `<h1>Search</h1><script>const c=new AbortController();fetch('./index.html',{signal:c.signal});c.abort()</script>`},
	} {
		t.Run(name, func(t *testing.T) {
			app, err := s.Create(t.Context(), "Trips", "travel")
			if err != nil {
				t.Fatal(err)
			}
			writeBuild(t, app, files)
			if _, err := s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAReactAppIsPublished(t *testing.T) {
	s := checkedStore(t)
	source, err := os.ReadFile("testdata/checklist.tsx")
	if err != nil {
		t.Fatal(err)
	}
	app, err := s.Create(t.Context(), "Travel checklist", "travel")
	if err != nil {
		t.Fatal(err)
	}
	if app, err = publishTestReact(t, s, t.Context(), app.ID, string(source), ""); err != nil || !app.Published {
		t.Fatal(err)
	}
	if _, err = publishTestReact(t, s, t.Context(), app.ID, "import React from 'react';export default function App(){return <p>{[].days.length}</p>}", ""); err == nil || !strings.Contains(err.Error(), "TypeError") {
		t.Fatal(err)
	}
}

// The build is opened with the app's records and uploads, and changes none of them.
func TestTheCheckReadsTheRecordsAndChangesNothing(t *testing.T) {
	s := checkedStore(t)
	app, err := s.Create(t.Context(), "Trips", "travel")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteRecords(t.Context(), app.ID, []RecordMutation{recordEdit("a", "put", "trips", "1", `{"city":"Lisbon","days":3}`)}); err != nil {
		t.Fatal(err)
	}
	photo, err := s.ImportAsset(t.Context(), app.ID, "photo.png", strings.NewReader(string(testPhoto(t, color.RGBA{R: 200, A: 255}))))
	if err != nil {
		t.Fatal(err)
	}
	photoID, _ := json.Marshal(photo.ID)
	writeBuild(t, app, map[string]string{"index.html": workingPage, "app.css": "", "app.js": `
const trips=kami.records.collection('trips'), same=(a,b)=>{if(JSON.stringify(a)!==JSON.stringify(b))throw new Error(JSON.stringify(a)+' is not '+JSON.stringify(b))}
same((await trips.list({where:{days:{gte:3}},orderBy:'-days',limit:5})).map(t=>t.value.city),['Lisbon'])
await trips.patch('1',{days:9}); const added=await trips.put({city:'Porto'})
same((await trips.get('1')).value,{city:'Lisbon',days:9}); same(added.value,{city:'Porto'})
await trips.delete(added.id); same(await kami.records.collections(),['trips']); same((await kami.records.status()).pending,0)
await trips.get('none').then(()=>{throw new Error('found')},error=>same(error.code,'record_missing'))
await new Promise(ok=>trips.watch({},ok)); await new Promise(ok=>kami.subscribe(ok))
const image=new Image(); image.src=kami.assets.url(` + string(photoID) + `); await image.decode()
same((await kami.assets.get(` + string(photoID) + `)).id,` + string(photoID) + `)`})
	before, err := s.RecordPosition(t.Context(), app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist"); err != nil {
		t.Fatal(err)
	}
	after, err := s.RecordPosition(t.Context(), app.ID)
	record, recordErr := s.GetRecord(t.Context(), app.ID, "trips", "1")
	if err != nil || recordErr != nil || after != before || string(record.Value) != `{"city":"Lisbon","days":3}` {
		t.Fatal(before, after, string(record.Value), err, recordErr)
	}
}

func TestWithoutABrowserTheLiveAppStays(t *testing.T) {
	s, _ := testStore(t)
	app, err := s.Create(t.Context(), "Trips", "travel")
	if err != nil {
		t.Fatal(err)
	}
	writeBuild(t, app, map[string]string{"index.html": "<h1>First</h1>"})
	live, err := s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist")
	if err != nil {
		t.Fatal(err)
	}
	for name, look := range map[string]func(context.Context, LookProcess) ([]byte, error){
		"it does not start": func(context.Context, LookProcess) ([]byte, error) { return nil, errors.New("Chromium is missing") },
		"it says nothing":   func(context.Context, LookProcess) ([]byte, error) { return nil, nil },
	} {
		s.Look = look
		writeBuild(t, app, map[string]string{"index.html": "<h1>Second</h1>"})
		_, err = s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist")
		var refused *RefusedBuild
		if !errors.Is(err, ErrNotChecked) || errors.As(err, &refused) {
			t.Fatal(name, err)
		}
		if now, err := s.Get(t.Context(), app.ID); err != nil || now.Build != live.Build {
			t.Fatal(name, now, err)
		}
	}
}

// heldCheck stops the first look at a build until the test releases it. Later looks pass
// at once.
func heldCheck(t *testing.T, s *Store) (looking <-chan struct{}, release func()) {
	t.Helper()
	started, held := make(chan struct{}), make(chan struct{})
	release = sync.OnceFunc(func() { close(held) })
	t.Cleanup(release)
	var first atomic.Bool
	s.Look = func(ctx context.Context, _ LookProcess) ([]byte, error) {
		if first.CompareAndSwap(false, true) {
			close(started)
			select {
			case <-held:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return []byte(`[{"theme":"light","loaded":true},{"theme":"dark","loaded":true}]`), nil
	}
	return started, release
}

// finishes runs work that must not wait for a held check.
func finishes(t *testing.T, what string, work func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- work() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(what, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal(what, "waits for a check")
	}
}

func createApps(t *testing.T, s *Store, titles ...string) (made []App) {
	t.Helper()
	for _, title := range titles {
		app, err := s.Create(t.Context(), title, "travel")
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, app)
	}
	return made
}

func TestOtherAppsWorkWhileABuildIsChecked(t *testing.T) {
	s, _ := testStore(t)
	apps := createApps(t, s, "Checked", "Deleted", "Read")
	looking, release := heldCheck(t, s)
	writeBuild(t, apps[0], map[string]string{"index.html": "<h1>First</h1>"})
	published := make(chan error, 1)
	go func() {
		_, err := s.PublishFiles(t.Context(), apps[0].ID, apps[0].ProjectPath, "dist")
		published <- err
	}()
	<-looking
	// A deletion that waits also stops every read that comes after it.
	finishes(t, "deleting an App", func() error { return s.Delete(t.Context(), apps[1].ID) })
	finishes(t, "reading an App", func() error { _, err := s.RecordPosition(t.Context(), apps[2].ID); return err })
	release()
	if err := <-published; err != nil {
		t.Fatal(err)
	}
	if page, err := s.Application(t.Context(), apps[0].ID); err != nil || !strings.Contains(page.HTML, "First") {
		t.Fatal(page, err)
	}
}

func TestAnAppDeletedDuringItsCheckStaysDeleted(t *testing.T) {
	s, _ := testStore(t)
	app := createApps(t, s, "Trips")[0]
	looking, release := heldCheck(t, s)
	writeBuild(t, app, map[string]string{"index.html": "<h1>First</h1>"})
	published := make(chan error, 1)
	go func() {
		_, err := s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist")
		published <- err
	}()
	<-looking
	finishes(t, "deleting the App", func() error { return s.Delete(t.Context(), app.ID) })
	release()
	if err := <-published; !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	for _, root := range []string{s.appRoot, s.projectsRoot} {
		if _, err := os.Stat(filepath.Join(root, app.ID)); !os.IsNotExist(err) {
			t.Fatal("the publication brought files back", root, err)
		}
	}
}

func TestReplacingAnAppKeepsTheFilesOfABuildBeingChecked(t *testing.T) {
	s, _ := testStore(t)
	apps := createApps(t, s, "Trips", "Read")
	app := apps[0]
	looking, release := heldCheck(t, s)
	writeBuild(t, app, map[string]string{"index.html": "<h1>First</h1>"})
	type result struct {
		app App
		err error
	}
	published, replaced := make(chan result, 1), make(chan result, 1)
	go func() {
		v, err := s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist")
		published <- result{v, err}
	}()
	<-looking
	project, build := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(build, "index.html"), []byte("<h1>Second</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	go func() {
		v, err := s.Replace(t.Context(), app.ID, project, build, nil)
		replaced <- result{v, err}
	}()
	select {
	case early := <-replaced:
		t.Fatal("replaced while a build was being checked", early.err)
	case <-time.After(300 * time.Millisecond):
	}
	finishes(t, "reading an App", func() error { _, err := s.RecordPosition(t.Context(), apps[1].ID); return err })
	release()
	for _, done := range []<-chan result{published, replaced} {
		select {
		case v := <-done:
			if v.err != nil {
				t.Fatal(v.err)
			}
			f, _, err := s.openBuildFile(t.Context(), app.ID, v.app.Build, "index.html")
			if err != nil {
				t.Fatal("a published file is missing", err)
			}
			f.Close()
		case <-time.After(10 * time.Second):
			t.Fatal("publishing and replacing wait for each other")
		}
	}
	if page, err := s.Application(t.Context(), app.ID); err != nil || !strings.Contains(page.HTML, "Second") {
		t.Fatal(page, err)
	}
}
