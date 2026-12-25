package apps

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestApp(t *testing.T, s *Store) App {
	t.Helper()
	v, err := s.Create(t.Context(), "Trip", "travel")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func publishTree(t *testing.T, s *Store, id string, files map[string]string) App {
	t.Helper()
	v, err := s.PublishFiles(t.Context(), id, writeTree(t, t.TempDir(), files), ".")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func request(s *Store, method, path string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func blobNames(t *testing.T, s *Store, id string) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(s.blobRoot(id))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	return names
}

func TestSameFilesGiveTheSameBuild(t *testing.T) {
	s, _ := testStore(t)
	v := newTestApp(t, s)
	files := map[string]string{"index.html": "<h1>One</h1>", "code/main.js": "same text", "code/copy.js": "same text"}
	first := publishTree(t, s, v.ID, files)
	if first.Build == "" || !first.Published {
		t.Fatalf("%+v", first)
	}
	if again := publishTree(t, s, v.ID, files); again.Build != first.Build {
		t.Fatalf("the same files made build %s and then %s", first.Build, again.Build)
	}
	var current, named Build
	for path, into := range map[string]*Build{"current": &current, first.Build: &named} {
		w := request(s, "GET", "/v1/apps/"+v.ID+"/builds/"+path)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), into) != nil {
			t.Fatal(path, w.Code, w.Body)
		}
	}
	if fmt.Sprint(current) != fmt.Sprint(named) || current.ID != first.Build || len(current.Files) != 3 || current.Bytes != 30 {
		t.Fatalf("current %+v, named %+v", current, named)
	}
	if current.Files[0].Path != "code/copy.js" || current.Files[0].SHA256 != current.Files[1].SHA256 || current.Files[2].Size != 12 {
		t.Fatalf("%+v", current.Files)
	}
	// Two files with one content, index.html, the list, the empty source and the data.
	if names := blobNames(t, s, v.ID); len(names) != 5 {
		t.Fatalf("files are not stored once: %v", names)
	}
	seen := map[string]bool{first.Build: true}
	for _, changed := range []map[string]string{
		{"index.html": "<h1>Two</h1>", "code/main.js": "same text", "code/copy.js": "same text"},
		{"index.html": "<h1>One</h1>", "code/main.js": "same text", "code/moved.js": "same text"},
		{"index.html": "<h1>One</h1>", "code/main.js": "same text"},
	} {
		build := publishTree(t, s, v.ID, changed).Build
		if seen[build] {
			t.Fatalf("other files kept the build: %v", changed)
		}
		seen[build] = true
	}
}

func TestOpenPageKeepsLoadingItsOwnBuild(t *testing.T) {
	s, _ := testStore(t)
	v := newTestApp(t, s)
	version := func(n string) map[string]string {
		return map[string]string{"index.html": "<h1>" + n + "</h1>", "code/part.js": "part " + n, "art/a b.svg": "<svg>" + n + "</svg>"}
	}
	first := publishTree(t, s, v.ID, version("1"))
	publishTree(t, s, v.ID, version("2"))
	third := publishTree(t, s, v.ID, version("3"))
	for _, base := range []string{"/v1/apps/" + v.ID + "/app/app-key/builds/", "/v1/apps/" + v.ID + "/builds/"} {
		for build, n := range map[string]string{first.Build: "1", third.Build: "3"} {
			w := request(s, "GET", base+build+"/files/code/part.js")
			if w.Code != 200 || w.Body.String() != "part "+n {
				t.Fatal(base, n, w.Code, w.Body)
			}
			header := w.Header()
			if header.Get("Cache-Control") != "private, max-age=31536000, immutable" || header.Get("Access-Control-Allow-Origin") != "*" ||
				header.Get("X-Content-Type-Options") != "nosniff" || header.Get("Content-Security-Policy") != "" || header.Get("ETag") == "" {
				t.Fatal(header)
			}
			if again := request(s, "GET", base+build+"/files/code/part.js", "If-None-Match", header.Get("ETag")); again.Code != http.StatusNotModified {
				t.Fatal(again.Code)
			}
		}
		old := base + first.Build + "/files/"
		if w := request(s, "HEAD", old+"code/part.js"); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "6" {
			t.Fatal(w.Code, w.Header(), w.Body)
		}
		if w := request(s, "GET", old+"code/part.js", "Range", "bytes=1-3"); w.Code != 206 || w.Body.String() != "art" {
			t.Fatal(w.Code, w.Body)
		}
		for _, page := range []string{"index.html", "art/a%20b.svg"} {
			if w := request(s, "GET", old+page); w.Code != 200 || w.Header().Get("Content-Security-Policy") != "sandbox; default-src 'none'" {
				t.Fatal(page, w.Code, w.Header())
			}
		}
		for _, missing := range []string{old + "code/none.js", old + "code", old + "..%2f..%2fbuilds.json", base + strings.Repeat("0", 64) + "/files/index.html", base + "current/files/index.html"} {
			if w := request(s, "GET", missing); w.Code != 404 {
				t.Fatal(missing, w.Code)
			}
		}
	}
	other := newTestApp(t, s)
	publishTree(t, s, other.ID, version("other"))
	if w := request(s, "GET", "/v1/apps/"+other.ID+"/builds/"+first.Build+"/files/index.html"); w.Code != 404 {
		t.Fatal("another app's build was served", w.Code)
	}
}

func TestInterruptedPublicationKeepsTheLiveBuild(t *testing.T) {
	s, path := testStore(t)
	v := newTestApp(t, s)
	live := publishTree(t, s, v.ID, map[string]string{"index.html": "<h1>Works</h1>", "main.js": "works"})
	before := blobNames(t, s, v.ID)
	// The walk reaches the link only after it has stored the files before it.
	broken := writeTree(t, t.TempDir(), map[string]string{"index.html": "<h1>Broken</h1>", "main.js": "broken"})
	if err := os.Symlink(filepath.Join(broken, "main.js"), filepath.Join(broken, "z-link.js")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishFiles(t.Context(), v.ID, broken, "."); err == nil {
		t.Fatal("a build with a link was published")
	}
	check := func(when string) {
		t.Helper()
		got, err := s.Get(t.Context(), v.ID)
		page, pageErr := s.Application(t.Context(), v.ID)
		if err != nil || pageErr != nil || got.Build != live.Build || !strings.Contains(page.HTML, "Works") {
			t.Fatalf("%s: %+v %q %v %v", when, got, page.HTML, err, pageErr)
		}
		if after := blobNames(t, s, v.ID); fmt.Sprint(after) != fmt.Sprint(before) {
			t.Fatalf("%s: leftovers %v, want %v", when, after, before)
		}
	}
	check("after a failure")

	// The Host stops after storing some files, and while writing the list of builds.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	writeTree(t, s.blobRoot(v.ID), map[string]string{strings.Repeat("a", 64): "finished file", ".new-1": "half a fi"})
	writeTree(t, filepath.Join(s.appRoot, v.ID), map[string]string{"builds.json.new": `{"builds":[{"id":`})
	var err error
	if s, err = Open(path, filepath.Join(filepath.Dir(path), "projects")); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check("after a restart")
}

func TestEleventhBuildRemovesTheFirstButNeverTheLiveOne(t *testing.T) {
	s, _ := testStore(t)
	v := newTestApp(t, s)
	version := func(n int) map[string]string {
		return map[string]string{"index.html": fmt.Sprintf("<h1>%d</h1>", n), "shared.js": "shared"}
	}
	status := func(build string) int {
		return request(s, "GET", "/v1/apps/"+v.ID+"/builds/"+build+"/files/shared.js").Code
	}
	builds := []string{""}
	for n := 1; n <= 10; n++ {
		builds = append(builds, publishTree(t, s, v.ID, version(n)).Build)
	}
	first, err := s.Build(t.Context(), v.ID, builds[1])
	if err != nil || status(builds[1]) != 200 {
		t.Fatal(err, status(builds[1]))
	}
	builds = append(builds, publishTree(t, s, v.ID, version(11)).Build)
	if status(builds[1]) != 404 || status(builds[2]) != 200 || status(builds[11]) != 200 {
		t.Fatal(status(builds[1]), status(builds[2]), status(builds[11]))
	}
	names := blobNames(t, s, v.ID)
	if names[first.ID] || names[first.Files[0].SHA256] || !names[first.Files[1].SHA256] {
		t.Fatalf("only what no other build uses must go: %v", names)
	}
	// The oldest build is live again. The next one removes another build.
	if again := publishTree(t, s, v.ID, version(2)); again.Build != builds[2] {
		t.Fatal(again)
	}
	publishTree(t, s, v.ID, version(12))
	if status(builds[2]) != 200 || status(builds[3]) != 404 || status(builds[4]) != 200 {
		t.Fatal(status(builds[2]), status(builds[3]), status(builds[4]))
	}
}

func TestBuildKeepsItsSourceAndData(t *testing.T) {
	s, _ := testStore(t)
	v := newTestApp(t, s)
	if _, err := writeTestRecord(s, t.Context(), v.ID, recordSnapshot{Value: json.RawMessage(`{"day":1}`)}); err != nil {
		t.Fatal(err)
	}
	writeTree(t, v.ProjectPath, map[string]string{"src/main.ts": "first", "dist/index.html": "<h1>One</h1>", "node_modules/big/index.js": "installed", ".git/HEAD": "history"})
	if err := os.WriteFile(filepath.Join(v.ProjectPath, "build.sh"), []byte("build"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("src/main.ts", filepath.Join(v.ProjectPath, "entry.ts")); err != nil {
		t.Fatal(err)
	}
	kept := func() (keptBuild, map[string]sourceFile) {
		t.Helper()
		index, err := s.readIndex(v.ID)
		if err != nil || len(index.Builds) == 0 {
			t.Fatal(index, err)
		}
		files, err := s.sourceFiles(v.ID, index.Builds[0].Source)
		if err != nil {
			t.Fatal(err)
		}
		byPath := map[string]sourceFile{}
		for _, file := range files {
			byPath[file.Path] = file
		}
		return index.Builds[0], byPath
	}
	if _, err := s.PublishFiles(t.Context(), v.ID, v.ProjectPath, "dist"); err != nil {
		t.Fatal(err)
	}
	if _, err := writeTestRecord(s, t.Context(), v.ID, recordSnapshot{Value: json.RawMessage(`{"day":2}`)}); err != nil {
		t.Fatal(err)
	}
	build, source := kept()
	if len(source) != 4 || !source["build.sh"].Executable || source["src/main.ts"].Executable || source["entry.ts"].Link != "src/main.ts" {
		t.Fatalf("%+v", source)
	}
	if text := readText(s.blobPath(v.ID, source["src/main.ts"].SHA256)); text != "first" {
		t.Fatalf("source %q", text)
	}
	db, err := sql.Open("sqlite", "file:"+s.blobPath(v.ID, build.Data.SHA256)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var saved string
	if err := db.QueryRow("SELECT value FROM records WHERE collection='notes' AND id='main'").Scan(&saved); err != nil || saved != `{"day":1}` || build.Data.Revision != 1 {
		t.Fatal(saved, build, err)
	}
	// The same output from a changed source is the same build, with the newer source and data.
	writeTree(t, v.ProjectPath, map[string]string{"src/main.ts": "second"})
	if _, err := s.PublishFiles(t.Context(), v.ID, v.ProjectPath, "dist"); err != nil {
		t.Fatal(err)
	}
	next, source := kept()
	if next.ID != build.ID || next.Data.Revision != 2 || readText(s.blobPath(v.ID, source["src/main.ts"].SHA256)) != "second" {
		t.Fatalf("%+v %+v", next, source)
	}
}

func TestAppJSONCarriesBuildAndPosition(t *testing.T) {
	s, _ := testStore(t)
	v := newTestApp(t, s)
	read := func(path string) map[string]any {
		t.Helper()
		w := request(s, "GET", path)
		var result map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal(path, w.Code, w.Body)
		}
		return result
	}
	draft := read("/v1/apps/" + v.ID)
	if _, ok := draft["build"]; ok || draft["position"] != float64(0) || draft["published"] != false {
		t.Fatal(draft)
	}
	if w := request(s, "GET", "/v1/apps/"+v.ID+"/builds/current"); w.Code != 404 {
		t.Fatal(w.Code, w.Body)
	}
	if _, err := writeTestRecord(s, t.Context(), v.ID, recordSnapshot{Value: json.RawMessage(`{"n":1}`)}); err != nil {
		t.Fatal(err)
	}
	build := publishTree(t, s, v.ID, map[string]string{"index.html": "<h1>One</h1>"}).Build
	view := read("/v1/apps/" + v.ID + "/view")
	app := view["app"].(map[string]any)
	if app["build"] != build || app["position"] != float64(1) || !strings.Contains(view["html"].(string), "One") {
		t.Fatal(view)
	}
	if _, ok := view["state"]; ok {
		t.Fatal("the view still carries the polled state")
	}
	// A client sends the whole row back. Neither field can be set that way.
	app["title"], app["build"], app["position"] = "Renamed", "other", 99
	raw, _ := json.Marshal(app)
	r := httptest.NewRequest("PUT", "/v1/apps/"+v.ID, strings.NewReader(string(raw)))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	var saved App
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Title != "Renamed" || saved.Build != build || saved.Position != 1 {
		t.Fatal(w.Code, w.Body)
	}
	rows, err := s.List(t.Context())
	if err != nil || len(rows) != 1 || rows[0] != saved {
		t.Fatal(rows, err)
	}
}

func TestViewNeverMixesTwoBuilds(t *testing.T) {
	s, _ := testStore(t)
	v := newTestApp(t, s)
	pages := []map[string]string{{"index.html": "<h1>One</h1>"}, {"index.html": "<h1>Two</h1>"}}
	folders := []string{writeTree(t, t.TempDir(), pages[0]), writeTree(t, t.TempDir(), pages[1])}
	want := map[string]string{publishTree(t, s, v.ID, pages[1]).Build: "Two", publishTree(t, s, v.ID, pages[0]).Build: "One"}
	done := make(chan error, 1)
	go func() {
		var err error
		for n := range 30 {
			if _, e := s.PublishFiles(t.Context(), v.ID, folders[n%2], "."); e != nil {
				err = errors.Join(err, e)
			}
		}
		done <- err
	}()
	for {
		view, err := s.View(t.Context(), v.ID)
		if err != nil || want[view.App.Build] == "" || !strings.Contains(view.HTML, want[view.App.Build]) {
			t.Fatalf("build %s with page %q: %v", view.App.Build, view.HTML, err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
		}
	}
}
