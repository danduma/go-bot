package host

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"kami/harness/attachments"
	"kami/harness/skills"
	"kami/harness/tools"
	"kami/internal/apps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConversationFileCanBeKeptInApp(t *testing.T) {
	root := t.TempDir()
	files := attachments.FileStore{Root: root}
	content := []byte("Friday: family school trip")
	ref, err := files.SaveFile(t.Context(), bytes.NewReader(content), "school-notice.txt")
	if err != nil {
		t.Fatal(err)
	}
	// An Agent uses the existing attachment path to copy a file into its project.
	workspace := filepath.Join(root, "workspace")
	if err = os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(files.Path(ref))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(workspace, ref.Name), data, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := apps.Open(filepath.Join(root, "apps", "apps.sqlite"), filepath.Join(filepath.Dir(filepath.Join(root, "apps", "apps.sqlite")), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	v, err := store.Create(t.Context(), "Family", "dashboard")
	if err == nil {
		err = os.WriteFile(filepath.Join(v.ProjectPath, ref.Name), data, 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
	tool := appTool{store: store, fileRoot: workspace}
	args, _ := json.Marshal(map[string]any{"operation": "import_asset", "id": v.ID, "sourcePath": ref.Name})
	result, err := tool.Execute(t.Context(), args)
	if err != nil {
		t.Fatal(err)
	}
	var asset apps.Asset
	if json.Unmarshal([]byte(result), &asset) != nil || asset.ID == "" {
		t.Fatal(result)
	}
	if err = os.Remove(filepath.Join(v.ProjectPath, ref.Name)); err != nil {
		t.Fatal(err)
	}
	reply := httptest.NewRecorder()
	store.Handler().ServeHTTP(reply, httptest.NewRequest("GET", "/v1/apps/"+v.ID+"/assets/"+asset.ID+"/content", nil))
	if reply.Code != 200 || !bytes.Equal(reply.Body.Bytes(), content) {
		t.Fatalf("resource depended on working copy: %d", reply.Code)
	}
}

func TestAppBuilderDiscoveryAndUserPreservation(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".dsh")
	if e := os.MkdirAll(home, 0700); e != nil {
		t.Fatal(e)
	}
	if e := seedAppBuilder(home, ""); e != nil {
		t.Fatal(e)
	}
	registry := &skills.Registry{DSHHome: home}
	tool := tools.Skill{Registry: registry, Lookup: func() skills.Lookup { return skills.Lookup{} }}
	loaded, e := tool.Execute(context.Background(), json.RawMessage(`{"name":"app-builder"}`))
	if e != nil || !strings.Contains(loaded, "references/platform.md") {
		t.Fatalf("%s %v", loaded, e)
	}
	path := filepath.Join(home, "skills", "app-builder", "SKILL.md")
	os.WriteFile(path, []byte("user-owned"), 0600)
	if e = seedAppBuilder(home, ""); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "user-owned" {
		t.Fatal("overwrote customization")
	}
}
func TestAppToolCreateAndWorkspaceBoundary(t *testing.T) {
	root := t.TempDir()
	s, e := apps.Open(filepath.Join(root, "apps.sqlite"), filepath.Join(filepath.Dir(filepath.Join(root, "apps.sqlite")), "projects"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	workspace := filepath.Join(root, "work")
	os.Mkdir(workspace, 0700)
	tool := appTool{store: s, fileRoot: workspace}
	result, e := tool.Execute(context.Background(), json.RawMessage(`{"operation":"create","title":"Trip","type":"travel"}`))
	if e != nil {
		t.Fatal(e)
	}
	var v apps.App
	json.Unmarshal([]byte(result), &v)
	if v.Type != "travel" {
		t.Fatal(result)
	}
	for _, change := range []struct{ fields, want string }{
		{`"title":"Weekend"`, "travel"},
		{`"type":"reading"`, "reading"},
	} {
		result, e = tool.Execute(t.Context(), json.RawMessage(`{"operation":"update","id":"`+v.ID+`",`+change.fields+`}`))
		if e != nil {
			t.Fatal(e)
		}
		if json.Unmarshal([]byte(result), &v) != nil || v.Type != change.want {
			t.Fatal(result)
		}
	}
	secret := filepath.Join(root, "private.tsx")
	os.WriteFile(secret, []byte("private"), 0600)
	os.Symlink(secret, filepath.Join(workspace, "escape.tsx"))
	for _, name := range []string{"../private.tsx", "escape.tsx", secret} {
		if _, e = tool.projectFile(name, apps.MaxRecordBytes, "JSON data"); e == nil {
			t.Fatalf("source escaped workspace: %s", name)
		}
	}
}

func TestAppDataExportDoesNotOverwriteOrEscape(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	if e := os.Mkdir(workspace, 0700); e != nil {
		t.Fatal(e)
	}
	tool := appTool{fileRoot: workspace}
	if e := tool.exportDataFile("source.tsx", "original"); e != nil {
		t.Fatal(e)
	}
	if e := tool.exportDataFile("source.tsx", "replacement"); e == nil {
		t.Fatal("overwrote an existing file")
	}
	if e := os.Symlink(root, filepath.Join(workspace, "escape")); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"../outside.tsx", "escape/outside.tsx", filepath.Join(root, "outside.tsx")} {
		if e := tool.exportDataFile(name, "secret"); e == nil {
			t.Fatalf("export escaped workspace: %s", name)
		}
	}
	content, e := tool.projectFile("source.tsx", apps.MaxRecordBytes, "JSON data")
	if e != nil || content != "original" {
		t.Fatalf("%q %v", content, e)
	}
}

func TestPublishAndExportOrdinaryApplication(t *testing.T) {
	root := t.TempDir()
	store, err := apps.Open(filepath.Join(root, "apps.sqlite"), filepath.Join(filepath.Dir(filepath.Join(root, "apps.sqlite")), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	v, err := store.Create(t.Context(), "App", "")
	if err != nil {
		t.Fatal(err)
	}
	dist := filepath.Join(v.ProjectPath, "dist")
	os.MkdirAll(filepath.Join(dist, "my-images"), 0700)
	os.WriteFile(filepath.Join(dist, "index.html"), []byte(`<html><head></head><body><img src="./my-images/cover.png"></body></html>`), 0600)
	os.WriteFile(filepath.Join(dist, "my-images", "cover.png"), []byte("image bytes"), 0600)
	tool := appTool{store: store, fileRoot: root}
	for _, operation := range []string{"publish", "export_app"} {
		sourcePath := "dist"
		if operation == "export_app" {
			sourcePath = "exported.zip"
		}
		args, _ := json.Marshal(map[string]any{"operation": operation, "id": v.ID, "sourcePath": sourcePath})
		if _, err = tool.Execute(t.Context(), args); err != nil {
			t.Fatal(err)
		}
	}
	archive, err := zip.OpenReader(filepath.Join(v.ProjectPath, "exported.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	seen := map[string]bool{}
	for _, file := range archive.File {
		seen[file.Name] = true
	}
	if seen["source/exported.zip"] || !seen["records.sqlite"] || !seen["source/dist/my-images/cover.png"] {
		t.Fatal(seen)
	}
	for _, op := range []string{"prepare", "preview", "publish_build", "rollback", "releases", "backup", "restore", "builds"} {
		args, _ := json.Marshal(map[string]any{"operation": op, "id": v.ID})
		if err = tool.Validate(args); err == nil {
			t.Fatal("retired operation accepted", op)
		}
	}
}

func TestAppRecordToolRoundTripAndQuery(t *testing.T) {
	store, err := apps.Open(filepath.Join(t.TempDir(), "apps.sqlite"), filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	app, _ := store.Create(t.Context(), "Notes", "")
	tool := appTool{store: store}
	write := json.RawMessage(`{"operation":"write","id":"` + app.ID + `","changes":[{"changeId":"one","operation":"put","collection":"notes","id":"1","value":{"text":"saved"}}]}`)
	if _, err := tool.Execute(t.Context(), write); err != nil {
		t.Fatal(err)
	}
	raw, err := tool.Execute(t.Context(), json.RawMessage(`{"operation":"query","id":"`+app.ID+`","query":"SELECT json_extract(value,'$.text') FROM records WHERE collection=?","args":["notes"]}`))
	if err != nil || !strings.Contains(raw, `"saved"`) {
		t.Fatal(raw, err)
	}
	for _, op := range []string{"read_data", "write_data"} {
		if tool.Validate(json.RawMessage(`{"operation":"`+op+`","id":"`+app.ID+`"}`)) == nil {
			t.Fatal("retired blob API", op)
		}
	}
}

func TestAppProjectIsIndependentOfConversationWorkspaces(t *testing.T) {
	root := t.TempDir()
	projects := filepath.Join(root, "workspaces", "apps")
	store, err := apps.Open(filepath.Join(root, "apps.sqlite"), projects)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	first := appTool{store: store, fileRoot: filepath.Join(root, "chat-one")}
	raw, err := first.Execute(t.Context(), json.RawMessage(`{"operation":"create","title":"Shared project"}`))
	if err != nil {
		t.Fatal(err)
	}
	var app apps.App
	if json.Unmarshal([]byte(raw), &app) != nil || app.ProjectPath != filepath.Join(projects, app.ID) {
		t.Fatal(raw)
	}
	if strings.Contains(raw, "sessionId") {
		t.Fatal("App retained a conversation binding", raw)
	}
	dist := filepath.Join(app.ProjectPath, "dist")
	os.MkdirAll(dist, 0700)
	os.WriteFile(filepath.Join(dist, "index.html"), []byte("<h1>Independent project</h1>"), 0600)
	second := appTool{store: store, fileRoot: filepath.Join(root, "chat-two")}
	args, _ := json.Marshal(map[string]string{"operation": "publish", "id": app.ID, "sourcePath": "dist"})
	if _, err = second.Execute(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(root, "chat-one"))
	os.RemoveAll(filepath.Join(root, "chat-two"))
	got, err := store.Application(t.Context(), app.ID)
	if err != nil || !strings.Contains(got.HTML, "Independent project") {
		t.Fatal(got, err)
	}
	for _, op := range []string{"define_action", "invoke_action", "action_runs", "set_refresh", "run_refresh", "complete_action_run"} {
		args, _ = json.Marshal(map[string]string{"operation": op, "id": app.ID})
		if second.Validate(args) == nil {
			t.Fatal("retired Agent execution API", op)
		}
	}
}

func TestIndependentAppAgentsMergeDifferentFields(t *testing.T) {
	store, err := apps.Open(filepath.Join(t.TempDir(), "apps.sqlite"), filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	app, _ := store.Create(t.Context(), "Shared", "")
	tools := []appTool{{store: store}, {store: store}}
	for i, field := range []string{`"userNote":"keep"`, `"status":"new"`} {
		raw := json.RawMessage(`{"operation":"write","id":"` + app.ID + `","changes":[{"changeId":"` + string(rune('a'+i)) + `","operation":"put","collection":"notes","id":"1","value":{` + field + `}}]}`)
		if _, err := tools[i].Execute(t.Context(), raw); err != nil {
			t.Fatal(err)
		}
	}
	record, err := store.GetRecord(t.Context(), app.ID, "notes", "1")
	if err != nil || string(record.Value) != `{"status":"new","userNote":"keep"}` {
		t.Fatal(record, err)
	}
}
