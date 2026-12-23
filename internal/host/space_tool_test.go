package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"kami/harness/attachments"
	"kami/harness/skills"
	"kami/harness/tools"
	"kami/internal/spaces"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConversationFileCanBeKeptInSpace(t *testing.T) {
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
	store, err := spaces.Open(filepath.Join(root, "spaces", "spaces.sqlite"), filepath.Join(filepath.Dir(filepath.Join(root, "spaces", "spaces.sqlite")), "projects"))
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
	tool := spaceTool{store: store, fileRoot: workspace}
	args, _ := json.Marshal(map[string]any{"operation": "import_asset", "id": v.ID, "sourcePath": ref.Name})
	result, err := tool.Execute(t.Context(), args)
	if err != nil {
		t.Fatal(err)
	}
	var asset spaces.Asset
	if json.Unmarshal([]byte(result), &asset) != nil || asset.ID == "" {
		t.Fatal(result)
	}
	if err = os.Remove(filepath.Join(v.ProjectPath, ref.Name)); err != nil {
		t.Fatal(err)
	}
	reply := httptest.NewRecorder()
	store.Handler().ServeHTTP(reply, httptest.NewRequest("GET", "/v1/spaces/"+v.ID+"/assets/"+asset.ID+"/content", nil))
	if reply.Code != 200 || !bytes.Equal(reply.Body.Bytes(), content) {
		t.Fatalf("resource depended on working copy: %d", reply.Code)
	}
}

func TestSpaceBuilderDiscoveryAndUserPreservation(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".dsh")
	if e := os.MkdirAll(home, 0700); e != nil {
		t.Fatal(e)
	}
	if e := seedSpaceBuilder(home, ""); e != nil {
		t.Fatal(e)
	}
	registry := &skills.Registry{DSHHome: home}
	tool := tools.Skill{Registry: registry, Lookup: func() skills.Lookup { return skills.Lookup{} }}
	loaded, e := tool.Execute(context.Background(), json.RawMessage(`{"name":"space-builder"}`))
	if e != nil || !strings.Contains(loaded, "references/platform.md") {
		t.Fatalf("%s %v", loaded, e)
	}
	path := filepath.Join(home, "skills", "space-builder", "SKILL.md")
	os.WriteFile(path, []byte("user-owned"), 0600)
	if e = seedSpaceBuilder(home, ""); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "user-owned" {
		t.Fatal("overwrote customization")
	}
}
func TestSpaceToolCreateAndWorkspaceBoundary(t *testing.T) {
	root := t.TempDir()
	s, e := spaces.Open(filepath.Join(root, "spaces.sqlite"), filepath.Join(filepath.Dir(filepath.Join(root, "spaces.sqlite")), "projects"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	workspace := filepath.Join(root, "work")
	os.Mkdir(workspace, 0700)
	tool := spaceTool{store: s, fileRoot: workspace}
	result, e := tool.Execute(context.Background(), json.RawMessage(`{"operation":"create","title":"Trip","type":"travel"}`))
	if e != nil {
		t.Fatal(e)
	}
	var v spaces.Space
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
		if _, e = tool.projectFile(name, spaces.MaxData, "JSON data"); e == nil {
			t.Fatalf("source escaped workspace: %s", name)
		}
	}
}

func TestSpaceDataExportDoesNotOverwriteOrEscape(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	if e := os.Mkdir(workspace, 0700); e != nil {
		t.Fatal(e)
	}
	tool := spaceTool{fileRoot: workspace}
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
	content, e := tool.projectFile("source.tsx", spaces.MaxData, "JSON data")
	if e != nil || content != "original" {
		t.Fatalf("%q %v", content, e)
	}
}

func TestPublishAndExportOrdinaryApplication(t *testing.T) {
	root := t.TempDir()
	store, err := spaces.Open(filepath.Join(root, "spaces.sqlite"), filepath.Join(filepath.Dir(filepath.Join(root, "spaces.sqlite")), "projects"))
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
	tool := spaceTool{store: store, fileRoot: root}
	for _, operation := range []string{"publish", "export_app"} {
		sourcePath := "dist"
		if operation == "export_app" {
			sourcePath = "exported"
		}
		args, _ := json.Marshal(map[string]any{"operation": operation, "id": v.ID, "sourcePath": sourcePath})
		if _, err = tool.Execute(t.Context(), args); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(v.ProjectPath, "exported", "my-images", "cover.png"))
	if err != nil || string(raw) != "image bytes" {
		t.Fatal(string(raw), err)
	}
	for _, op := range []string{"prepare", "preview", "publish_build", "rollback", "releases", "backup", "restore", "builds"} {
		args, _ := json.Marshal(map[string]any{"operation": op, "id": v.ID})
		if err = tool.Validate(args); err == nil {
			t.Fatal("retired operation accepted", op)
		}
	}
}

func TestSpaceJSONFileRoundTripAndReceipt(t *testing.T) {
	root := t.TempDir()
	store, err := spaces.Open(filepath.Join(root, "spaces.sqlite"), filepath.Join(filepath.Dir(filepath.Join(root, "spaces.sqlite")), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	v, err := store.Create(t.Context(), "JSON app", "")
	if err != nil {
		t.Fatal(err)
	}
	tool := spaceTool{store: store, fileRoot: root}
	execute := func(op string, fields map[string]any) string {
		t.Helper()
		fields["operation"], fields["id"] = op, v.ID
		b, _ := json.Marshal(fields)
		out, e := tool.Execute(t.Context(), b)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	raw := `{"自由字段":"` + strings.Repeat("a", 60<<10) + `","nested":[true,null,{"x":2}]}`
	if err = os.WriteFile(filepath.Join(v.ProjectPath, "input.json"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	receipt := execute("write_data", map[string]any{"dataPath": "input.json"})
	if !strings.Contains(receipt, `"saved":true`) || strings.Contains(receipt, strings.Repeat("a", 100)) {
		t.Fatal("write returned full data rather than receipt", receipt)
	}
	direct := execute("read_data", map[string]any{})
	if len(direct) <= 24<<10 || !strings.Contains(direct, strings.Repeat("a", 100)) {
		t.Fatal("private Space cap still active")
	}
	execute("read_data", map[string]any{"dataPath": "output.json"})
	out, err := os.ReadFile(filepath.Join(v.ProjectPath, "output.json"))
	if err != nil || string(out) != raw {
		t.Fatal("JSON file truncated", err)
	}
	for _, args := range []map[string]any{{"operation": "records", "id": v.ID}, {"operation": "write_data", "id": v.ID, "dataPath": "input.json", "value": map[string]any{}}, {"operation": "write_data", "id": v.ID, "dataPath": "../outside.json"}} {
		b, _ := json.Marshal(args)
		if _, err = tool.Execute(t.Context(), b); err == nil {
			t.Fatal("invalid old/ambiguous/path operation accepted", args)
		}
	}
}

func TestSpaceProjectIsIndependentOfConversationWorkspaces(t *testing.T) {
	root := t.TempDir()
	projects := filepath.Join(root, "workspaces", "spaces")
	store, err := spaces.Open(filepath.Join(root, "spaces.sqlite"), projects)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	first := spaceTool{store: store, fileRoot: filepath.Join(root, "chat-one")}
	raw, err := first.Execute(t.Context(), json.RawMessage(`{"operation":"create","title":"Shared project"}`))
	if err != nil {
		t.Fatal(err)
	}
	var app spaces.Space
	if json.Unmarshal([]byte(raw), &app) != nil || app.ProjectPath != filepath.Join(projects, app.ID) {
		t.Fatal(raw)
	}
	if strings.Contains(raw, "sessionId") {
		t.Fatal("Space retained a conversation binding", raw)
	}
	dist := filepath.Join(app.ProjectPath, "dist")
	os.MkdirAll(dist, 0700)
	os.WriteFile(filepath.Join(dist, "index.html"), []byte("<h1>Independent project</h1>"), 0600)
	second := spaceTool{store: store, fileRoot: filepath.Join(root, "chat-two")}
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

func TestIndependentSpaceAgentsCannotOverwriteEachOthersObservedData(t *testing.T) {
	root := t.TempDir()
	store, err := spaces.Open(filepath.Join(root, "spaces.sqlite"), filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	row, err := store.Create(t.Context(), "Shared Space", "")
	if err != nil {
		t.Fatal(err)
	}
	first := spaceTool{store: store, observed: &sync.Map{}}
	second := spaceTool{store: store, observed: &sync.Map{}}
	read := json.RawMessage(`{"operation":"read_data","id":"` + row.ID + `"}`)
	for _, tool := range []spaceTool{first, second} {
		if _, err := tool.Execute(t.Context(), read); err != nil {
			t.Fatal(err)
		}
	}
	write := func(tool spaceTool, value string) error {
		_, err := tool.Execute(t.Context(), json.RawMessage(`{"operation":"write_data","id":"`+row.ID+`","value":`+value+`}`))
		return err
	}
	if err := write(first, `{"userNote":"keep"}`); err != nil {
		t.Fatal(err)
	}
	if err := write(second, `{"status":"new"}`); !errors.Is(err, spaces.ErrDataConflict) {
		t.Fatalf("stale Agent overwrote data: %v", err)
	}
	if _, err := second.Execute(t.Context(), read); err != nil {
		t.Fatal(err)
	}
	if err := write(second, `{"userNote":"keep","status":"new"}`); err != nil {
		t.Fatal(err)
	}
}

func TestFailedSpaceExportDoesNotAdvanceObservedRevision(t *testing.T) {
	root := t.TempDir()
	store, err := spaces.Open(filepath.Join(root, "spaces.sqlite"), filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	row, err := store.Create(t.Context(), "App", "")
	if err != nil {
		t.Fatal(err)
	}
	tool := spaceTool{store: store, observed: &sync.Map{}}
	read := json.RawMessage(`{"operation":"read_data","id":"` + row.ID + `","dataPath":"snapshot.json"}`)
	if _, err := tool.Execute(t.Context(), read); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteData(t.Context(), row.ID, spaces.Data{Value: json.RawMessage(`{"userEdit":true}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(t.Context(), read); err == nil {
		t.Fatal("export should refuse to overwrite the snapshot")
	}
	if _, err := tool.Execute(t.Context(), json.RawMessage(`{"operation":"write_data","id":"`+row.ID+`","value":{}}`)); !errors.Is(err, spaces.ErrDataConflict) {
		t.Fatalf("failed read allowed overwriting unseen data: %v", err)
	}
}
