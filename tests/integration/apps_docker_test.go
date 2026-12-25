package integration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"kami/internal/config"
	"net"
	"net/http"
	"net/http/httptest"
	"os"

	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDockerAppsPublishAndRecovery(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("requires built Host image")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	var appID atomic.Value
	var sawTool, sawShellPromotion atomic.Bool
	model := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fixtureTitleResponse(w, r) {
			return
		}
		body, _ := io.ReadAll(r.Body)
		var request struct {
			Tools []struct{ Name string }
			Input []struct {
				Type   string
				CallID string `json:"call_id"`
				Output string
			}
		}
		if json.Unmarshal(body, &request) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		toolNames := map[string]bool{}
		for _, tool := range request.Tools {
			toolNames[tool.Name] = true
		}
		if !toolNames["app"] || !toolNames["show_app"] || toolNames["app_agent"] {
			t.Error("App tools did not follow the effective preset")
		}
		outputs := map[string]string{}
		for _, item := range request.Input {
			if item.Type == "function_call_output" {
				outputs[item.CallID] = item.Output
			}
		}
		output := []map[string]any{{"type": "message", "id": "apps-done", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "Published."}}}}
		{
			sawTool.Store(toolNames["app"])
			for _, name := range []string{"shellexecute", "job_output", "job_list", "job_kill"} {
				if !toolNames[name] {
					t.Errorf("Standard Agent is missing common tool %s", name)
				}
			}
			if outputs["app-shell-fixture"] == "" {
				output = []map[string]any{webCall("app-shell-fixture", "shellexecute", `{"command":"sleep 1.2; printf app-shell-complete","timeout_seconds":1}`)}
			} else if outputs["app-shell-output"] == "" {
				result := outputs["app-shell-fixture"]
				sawShellPromotion.Store(strings.Contains(result, "promoted_after=1s"))
				var id string
				for _, field := range strings.Fields(result) {
					if strings.HasPrefix(field, "job_id=") {
						id = strings.TrimPrefix(field, "job_id=")
						break
					}
				}
				args, _ := json.Marshal(map[string]any{"job_id": id, "wait": true, "timeout_ms": 10000})
				output = []map[string]any{webCall("app-shell-output", "job_output", string(args))}
			} else if outputs["app-publish-fixture"] == "" {
				if !strings.Contains(outputs["app-shell-output"], "app-shell-complete") || !strings.Contains(outputs["app-shell-output"], "status=completed") {
					t.Errorf("Standard Agent did not read the managed command result: %s", outputs["app-shell-output"])
				}
				args, _ := json.Marshal(map[string]any{"operation": "publish", "id": appID.Load(), "sourcePath": "dist"})
				output = []map[string]any{webCall("app-publish-fixture", "app", string(args))}
			} else if outputs["app-show-fixture"] == "" {
				args, _ := json.Marshal(map[string]any{"id": appID.Load()})
				output = []map[string]any{webCall("app-show-fixture", "show_app", string(args))}
			} else if !strings.Contains(outputs["app-show-fixture"], "preview card") {
				t.Errorf("show_app failed: %s", outputs["app-show-fixture"])
			}
		}
		data, _ := json.Marshal(map[string]any{"type": "response.completed", "response": map[string]any{"id": "apps-model", "status": "completed", "output": output}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: response.completed\ndata: %s\n\n", data)
	}))
	listener, e := net.Listen("tcp", "0.0.0.0:0")
	if e != nil {
		t.Fatal(e)
	}
	model.Listener = listener
	model.Start()
	defer model.Close()
	c := dockerFixtureConfig()
	c.Model.Main = config.MainModel{Provider: "custom", Name: "app-fixture", Protocol: "responses", BaseURL: fmt.Sprintf("http://host.docker.internal:%d", listener.Addr().(*net.TCPAddr).Port), Auth: "bearer", APIKey: "fixture-key", ContextWindow: config.ModelContextWindow}
	c.Web.Provider, c.Web.APIKey = "deepseek", "fixture-key"
	manager := newFixtureManager(t, c)
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if e := manager.Delete(cleanup); e != nil {
			t.Error(e)
		}
	}()
	if e = manager.Ensure(ctx); e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(manager.Handler())
	defer server.Close()
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		req, e := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Content-Type", "application/json")
		res, e := server.Client().Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	var created struct{ SessionID string }
	json.Unmarshal(call("POST", "/v1/sessions", "", 201), &created)
	if created.SessionID == "" {
		t.Fatal("missing session")
	}
	var app struct {
		ID        string
		Type      string
		Build     string
		Published bool
	}
	json.Unmarshal(call("POST", "/v1/apps", `{"title":"Travel","type":"travel"}`, 200), &app)
	appID.Store(app.ID)
	manager.Exec(t, ctx, "sh", "-ec", `cd "$1"
node -e 'const assert=require("node:assert/strict");assert.equal(require("react").version,"19.3.1");assert.equal(require("react-dom").version,"19.3.1");assert.equal(require("three").REVISION,"187");require.resolve("three/addons/loaders/GLTFLoader.js");require.resolve("@kami/apps")'
command -v vite
command -v tsc`, "app-dependencies", "/root/harness/workspaces/apps/"+app.ID)
	source := `<html><head></head><body><h1>Travel</h1><script type="module" src="./app.js"></script></body></html>`
	manager.Exec(t, ctx, "node", "-e", `const fs=require('fs'),p=process.argv[1];fs.mkdirSync(p,{recursive:true});fs.writeFileSync(p+'/index.html',Buffer.from(process.argv[2],'base64'));fs.writeFileSync(p+'/app.js',"document.body.dataset.ready='yes'")`, "/root/harness/workspaces/apps/"+app.ID+"/dist", base64.StdEncoding.EncodeToString([]byte(source)))
	streamReq, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/v1/sessions/"+created.SessionID+"/stream", nil)
	stream, e := server.Client().Do(streamReq)
	if e != nil {
		t.Fatal(e)
	}
	call("POST", "/v1/sessions/"+created.SessionID+"/messages", `{"content":"Publish app fixture."}`, 202)
	readWebTurn(t, stream.Body)
	stream.Body.Close()
	if !sawTool.Load() || !sawShellPromotion.Load() {
		t.Fatal("Direct App publishing or common Shell Job promotion was not exercised")
	}
	release := call("GET", "/v1/apps/"+app.ID+"/application", "", 200)
	if !bytes.Contains(release, []byte("Travel")) {
		t.Fatalf("missing bundle %s", release)
	}
	if err := json.Unmarshal(call("GET", "/v1/apps/"+app.ID, "", 200), &app); err != nil || app.Build == "" {
		t.Fatalf("published App has no build: %+v %v", app, err)
	}
	assetRequest, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/v1/apps/"+app.ID+"/app/"+manager.account+"/builds/"+app.Build+"/files/app.js", nil)
	assetRequest.Header.Set("Origin", "null")
	assetRequest.Header.Set("Sec-Fetch-Site", "cross-site")
	assetResponse, err := server.Client().Do(assetRequest)
	if err != nil {
		t.Fatal(err)
	}
	assetBody, _ := io.ReadAll(assetResponse.Body)
	assetResponse.Body.Close()
	if assetResponse.StatusCode != 200 || assetResponse.Header.Get("Access-Control-Allow-Origin") != "*" || !bytes.Contains(assetBody, []byte("dataset.ready")) {
		t.Fatalf("sandboxed browser cannot load application modules: %d %s", assetResponse.StatusCode, assetBody)
	}

	transcript := call("GET", "/v1/sessions/"+created.SessionID+"/transcript", "", 200)
	var history struct {
		Events []struct {
			Type string
			Data struct {
				App *struct {
					ID string `json:"id"`
				}
			}
		}
	}
	json.Unmarshal(transcript, &history)
	var card *struct {
		ID string `json:"id"`
	}
	for _, event := range history.Events {
		if event.Type == "tool/result" && event.Data.App != nil {
			card = event.Data.App
		}
	}
	if card == nil || card.ID != app.ID {
		t.Fatalf("no durable card: %s", transcript)
	}
	view := call("GET", "/v1/apps/"+app.ID+"/view", "", 200)
	if !bytes.Contains(view, []byte(`"html"`)) || bytes.Contains(view, []byte(`"source"`)) {
		t.Fatal("client view should contain compiled HTML and data, not TSX source")
	}
	if bytes.Contains(transcript, []byte("previewId")) {
		t.Fatal("show_app metadata must contain only the App ID")
	}
	call("POST", "/v1/apps/"+app.ID+"/records", `{"changes":[{"changeId":"seed-note","operation":"put","collection":"notes","id":"one","value":{"note":"survives replacement"}}]}`, 200)
	// Reusing a change ID for different content must not overwrite a committed record.
	call("POST", "/v1/apps/"+app.ID+"/records", `{"changes":[{"changeId":"seed-note","operation":"put","collection":"notes","id":"one","value":{"note":"stale overwrite"}}]}`, 409)
	manager.Exec(t, ctx, "sh", "-ec", `test -s /root/harness/.dsh/skills/app-builder/SKILL.md
test -s /root/harness/.dsh/skills/app-builder/references/platform.md
test ! -e /root/harness/.dsh/skills/app-builder/assets`)
	if e = manager.Stop(ctx); e != nil {
		t.Fatal(e)
	}
	if e = manager.Ensure(ctx); e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(call("GET", "/v1/sessions/"+created.SessionID+"/transcript", "", 200), []byte(`"app":{"id":"`+app.ID+`"}`)) {
		t.Fatal("chat card reference lost after replacement")
	}
	data := call("GET", "/v1/apps/"+app.ID+"/records/notes/one", "", 200)
	if !bytes.Contains(data, []byte("survives replacement")) {
		t.Fatal(string(data))
	}
	if !bytes.Equal(call("GET", "/v1/apps/"+app.ID+"/application", "", 200), release) {
		t.Fatal("release changed after Host replacement")
	}
	if err := json.Unmarshal(call("GET", "/v1/apps/"+app.ID, "", 200), &app); err != nil || app.Type != "travel" {
		t.Fatalf("business type changed after Host replacement: %+v %v", app, err)
	}
}
