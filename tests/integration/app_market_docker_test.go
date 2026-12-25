package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"kami/internal/appmarket"
	"kami/internal/apps"
	"kami/internal/testsupport/appmarketfixture"
)

func TestDockerPublicAppInstallationAndRestart(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("requires a built Host image and Docker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	m := newFixtureManager(t, dockerFixtureConfig())
	m.AppCatalogURL = appmarketfixture.Serve(t, true)
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := m.Delete(cleanup); err != nil {
			t.Error(err)
		}
	}()
	if err := m.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(m.Handler())
	defer server.Close()
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
		}
		return b
	}
	var view appmarket.View
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		if err := json.Unmarshal(call("GET", appmarket.Path, "", 200), &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Catalog) > 0 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(view.Catalog) == 0 {
		t.Fatal("catalog did not become ready", view)
	}
	const public = "travel-planner"
	call("POST", appmarket.Path+"/"+public+"/install", `{"language":"en"}`, 202)
	deadline = time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		_ = json.Unmarshal(call("GET", appmarket.Path, "", 200), &view)
		if view.Installations[public].AppID != "" {
			break
		}
		if view.Operations[public].State == "failed" {
			t.Fatal(view)
		}
		time.Sleep(100 * time.Millisecond)
	}
	id := view.Installations[public].AppID
	if id == "" {
		t.Fatal(view)
	}
	var app apps.App
	if err := json.Unmarshal(call("GET", "/v1/apps/"+id, "", 200), &app); err != nil || !app.Published {
		t.Fatal(app, err)
	}
	m.Exec(t, ctx, "python3", "-c", `import json,pathlib,sys
sid=sys.argv[1]; root=pathlib.Path('/root/harness')
project=root/'workspaces/apps'/sid
assert (project/'app.js').is_file()
assert not (project/'dist').exists()
assert not (project/'project').exists()
assert json.loads((root/'.dsh/apps/apps'/sid/'builds.json').read_text())['builds'][0]['id']==sys.argv[2]
record=json.loads((root/'.dsh/storages/account.json').read_text())['apps']['travel-planner']
assert record['appId']==sid and record['packageId'] and record['installedAt']
`, id, app.Build)
	call("POST", "/v1/apps/"+id+"/records", `{"changes":[{"changeId":"seed-itinerary","operation":"put","collection":"itineraries","id":"private","value":{"private":"keep this itinerary"}}]}`, 200)
	call("POST", appmarket.Path+"/"+public+"/install", `{}`, 202)
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(call("GET", appmarket.Path, "", 200), &view)
	if view.Installations[public].AppID != id {
		t.Fatal("installation identity changed after restart", view)
	}
	call("POST", appmarket.Path+"/"+public+"/install", `{}`, 202)
	if b := call("GET", "/v1/apps/"+id+"/records/itineraries/private", "", 200); !strings.Contains(string(b), "keep this itinerary") {
		t.Fatal(string(b))
	}
	if b := call("GET", "/v1/apps/"+id+"/app/"+m.account+"/builds/"+app.Build+"/files/styles.css", "", 200); !strings.Contains(string(b), ".workspace") {
		t.Fatal("published CSS missing")
	}
	var rows []apps.App
	_ = json.Unmarshal(call("GET", "/v1/apps", "", 200), &rows)
	if len(rows) != 1 {
		t.Fatal("repeat import created duplicates", rows)
	}
}
