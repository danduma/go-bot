package apps

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeleteRemovesOnlyTargetIncludingDataAndFiles(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	v, _ := s.Create(ctx, "Same title", "game")
	other, _ := s.Create(ctx, "Same title", "game")
	var build string
	for _, row := range []App{v, other} {
		published, err := publishTestHTML(t, s, ctx, row.ID, "<h1>Application</h1>")
		if err != nil {
			t.Fatal(err)
		}
		build = published.Build
		if err := os.WriteFile(filepath.Join(row.ProjectPath, "source.js"), []byte("source"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ImportAsset(ctx, row.ID, "notes.txt", strings.NewReader("private upload")); err != nil {
			t.Fatal(err)
		}
		if _, err := writeTestRecord(s, ctx, row.ID, recordSnapshot{Value: json.RawMessage(`{"keep":true}`)}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("DELETE", "/v1/apps/"+v.ID, nil))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	for _, table := range []string{"apps", "assets"} {
		col := "app_id"
		if table == "apps" {
			col = "id"
		}
		var count int
		if err := s.db.QueryRow("SELECT count(*) FROM "+table+" WHERE "+col+"=?", v.ID).Scan(&count); err != nil || count != 0 {
			t.Fatal(table, count, err)
		}
	}
	for _, root := range []string{s.appRoot, s.projectsRoot, s.assetRoot} {
		if _, err := os.Stat(filepath.Join(root, v.ID)); !os.IsNotExist(err) {
			t.Fatal("deleted path remains", root, err)
		}
		if _, err := os.Stat(filepath.Join(root, other.ID)); err != nil {
			t.Fatal("unrelated files removed", root, err)
		}
	}
	if data, err := readTestRecord(s, ctx, other.ID); err != nil || string(data.Value) != `{"keep":true}` {
		t.Fatal(data, err)
	}
	for _, suffix := range []string{"", "/view", "/data", "/assets", "/builds/current", "/app/test/builds/" + build + "/files/index.html"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/v1/apps/"+v.ID+suffix, nil))
		if w.Code != 404 {
			t.Fatal(suffix, w.Code, w.Body)
		}
	}
	if err := s.Delete(ctx, "../projects"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestUploadFinishingAfterDeletionCannotRecreateFiles(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	v, _ := s.Create(ctx, "Upload", "")
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() { _, err := s.ImportAsset(ctx, v.ID, "notes.txt", reader); done <- err }()
	// The first write proves the upload is consuming bytes outside its commit lock.
	if _, err := writer.Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	if err := <-done; !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.assetRoot, v.ID)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(s.assetRoot, ".uploads"))
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestDeleteCancelledBeforeCommitPreservesApp(t *testing.T) {
	s, _ := testStore(t)
	v, _ := s.Create(t.Context(), "Keep", "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Delete(ctx, v.ID); err == nil {
		t.Fatal("cancelled deletion succeeded")
	}
	if _, err := s.Get(t.Context(), v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(v.ProjectPath); err != nil {
		t.Fatal(err)
	}
}

func TestPublicationRacingDeletionLeavesNoApplication(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	v, _ := s.Create(ctx, "Publish", "")
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "index.html"), []byte("<h1>New</h1>"), 0600); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	done := make(chan error, 1)
	go func() { <-start; _, err := s.PublishFiles(ctx, v.ID, project, "."); done <- err }()
	close(start)
	if err := s.Delete(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.appRoot, v.ID)); !os.IsNotExist(err) {
		t.Fatal("publication resurrected deleted application", err)
	}
}
