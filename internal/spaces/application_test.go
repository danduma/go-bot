package spaces

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplicationDirectoryIsCompleteAndSeparateFromUploads(t *testing.T) {
	s, dbPath := testStore(t)
	ctx := t.Context()
	v, err := s.Create(ctx, "3D App", "game")
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	files := map[string]string{"index.html": `<html><head><script type="module" src="./code/main.js"></script></head><body><img src="./media/cover.png"></body></html>`, "code/main.js": `import './part.js';fetch('../models/scene.gltf')`, "code/part.js": "export const ready=true", "code/worker.mjs": `import './part.js';self.postMessage('ready')`, "media/cover.png": "static image", "media/active.svg": `<svg xmlns="http://www.w3.org/2000/svg"><script>parent.document</script></svg>`, "media/movie.mp4": "0123456789", "models/scene.gltf": `{"buffers":[{"uri":"geometry.bin"}]}`, "models/geometry.bin": "model bytes", "a folder/文件.dat": "ordinary file"}
	for name, text := range files {
		target := filepath.Join(project, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(target), 0700)
		os.WriteFile(target, []byte(text), 0600)
	}
	upload, err := s.ImportAsset(ctx, v.ID, "photo.txt", strings.NewReader("uploaded separately"))
	if err != nil {
		t.Fatal(err)
	}
	s.WriteData(ctx, v.ID, Data{Value: json.RawMessage(`{"photo":{"assetId":"` + upload.ID + `"}}`)})
	if v, err = s.PublishFiles(ctx, v.ID, project, "."); err != nil || !v.Published {
		t.Fatal(v, err)
	}
	os.RemoveAll(project)
	for name, text := range files {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/v1/spaces/"+v.ID+"/app/test/"+strings.ReplaceAll(name, " ", "%20"), nil)
		s.Handler().ServeHTTP(w, req)
		if w.Code != 200 || w.Body.String() != text {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
		policy := w.Header().Get("Content-Security-Policy")
		if name == "index.html" || name == "media/active.svg" {
			if policy != "sandbox; default-src 'none'" {
				t.Fatal("application documents can gain Controller origin", name, policy)
			}
		} else if policy != "" {
			t.Fatal("document policy imposed on an application resource", name, policy)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("application resource can be sniffed as an active document", name)
		}
	}
	app, err := s.Application(ctx, v.ID)
	if err != nil || !strings.Contains(app.HTML, "kamiSpace") || !strings.Contains(app.HTML, "./code/main.js") {
		t.Fatal(app, err)
	}
	page, err := s.Assets(ctx, v.ID, 0)
	if err != nil || len(page.Assets) != 1 {
		t.Fatal("application files entered upload store", page, err)
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name IN ('releases','builds','backups','actions','action_runs','refresh')").Scan(&count); err != nil || count != 0 {
		t.Fatal("retired application metadata tables", count, err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/v1/spaces/"+v.ID+"/app/test/media/movie.mp4", nil)
	r.Header.Set("Range", "bytes=2-4")
	s.Handler().ServeHTTP(w, r)
	if w.Code != 206 || w.Body.String() != "234" || w.Header().Get("Content-Range") != "bytes 2-4/10" {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err = s.PublishFiles(ctx, v.ID, t.TempDir(), "."); err == nil {
		t.Fatal("missing entry published")
	}
	next := t.TempDir()
	os.WriteFile(filepath.Join(next, "index.html"), []byte("<h1>New app</h1>"), 0600)
	if _, err = s.PublishFiles(ctx, v.ID, next, "."); err != nil {
		t.Fatal(err)
	}
	dirs, err := os.ReadDir(filepath.Join(s.appRoot, v.ID))
	if err != nil || len(dirs) != 2 {
		t.Fatal("retained application history", dirs, err)
	}
	data, err := s.ReadData(ctx, v.ID)
	if err != nil || !bytes.Contains(data.Value, []byte(upload.ID)) {
		t.Fatal("publication changed user data", err)
	}
	if _, err = s.Asset(ctx, v.ID, upload.ID); err != nil {
		t.Fatal("publication removed upload", err)
	}
	s.Close()
	s, err = Open(dbPath, filepath.Join(filepath.Dir(dbPath), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Application(ctx, v.ID)
	if err != nil || !strings.Contains(got.HTML, "New app") {
		t.Fatal("application lost after reopen", err)
	}
	for _, path := range []string{"builds", "releases", "backups", "actions", "action-runs", "refresh"} {
		w = httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/v1/spaces/"+v.ID+"/"+path, nil))
		if w.Code != 404 {
			t.Fatal("retired route", path, w.Code)
		}
	}
}

func TestApplicationPublicationRejectsEscapesAndPreservesCurrent(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	v, _ := s.Create(ctx, "App", "")
	if _, err := publishTestHTML(t, s, ctx, v.ID, "<h1>Keep</h1>"); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "private"), []byte("private"), 0600)
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "index.html"), []byte("<h1>Bad</h1>"), 0600)
	os.Symlink(filepath.Join(outside, "private"), filepath.Join(root, "escape"))
	if _, err := s.PublishFiles(ctx, v.ID, root, "."); err == nil {
		t.Fatal("symlink published")
	}
	if _, err := s.PublishFiles(ctx, v.ID, root, outside); err == nil {
		t.Fatal("workspace escape published")
	}
	app, err := s.Application(ctx, v.ID)
	if err != nil || !strings.Contains(app.HTML, "Keep") {
		t.Fatal("failed publication changed app", err)
	}

}

func TestApplicationPublicationDoesNotWriteApplicationMetadataToSQLite(t *testing.T) {
	s, _ := testStore(t)
	v, err := s.Create(t.Context(), "App", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("CREATE TRIGGER reject_application_sql BEFORE UPDATE ON spaces BEGIN SELECT RAISE(FAIL,'publication must use disk'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err = publishTestHTML(t, s, t.Context(), v.ID, "<h1>Disk application</h1>"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(t.Context(), v.ID)
	if err != nil || !got.Published || got.UpdatedAt < v.UpdatedAt {
		t.Fatal(got, err)
	}
}
