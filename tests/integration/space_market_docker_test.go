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

	"kami/internal/spacemarket"
	"kami/internal/spaces"
	"kami/internal/testsupport/spacemarketfixture"
)

func TestDockerPublicSpaceInstallationAndRestart(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("requires a built Host image and Docker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	m := newFixtureManager(t, dockerFixtureConfig())
	m.SpaceCatalogURL = spacemarketfixture.Serve(t, true)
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
	var view spacemarket.View
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		if err := json.Unmarshal(call("GET", spacemarket.Path, "", 200), &view); err != nil {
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
	call("POST", spacemarket.Path+"/"+public+"/install", `{"language":"en"}`, 202)
	deadline = time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		_ = json.Unmarshal(call("GET", spacemarket.Path, "", 200), &view)
		if view.Installations[public].SpaceID != "" {
			break
		}
		if view.Operations[public].State == "failed" {
			t.Fatal(view)
		}
		time.Sleep(100 * time.Millisecond)
	}
	id := view.Installations[public].SpaceID
	if id == "" {
		t.Fatal(view)
	}
	var space spaces.Space
	if err := json.Unmarshal(call("GET", "/v1/spaces/"+id, "", 200), &space); err != nil || !space.Published {
		t.Fatal(space, err)
	}
	m.Exec(t, ctx, "python3", "-c", `import json,pathlib,sys
sid=sys.argv[1]; root=pathlib.Path('/root/harness')
project=root/'workspaces/spaces'/sid
assert (project/'app.js').is_file()
assert not (project/'dist').exists()
assert not (project/'project').exists()
assert (root/'.dsh/spaces/apps'/sid/'current/files/index.html').is_file()
record=json.loads((root/'.dsh/storages/account.json').read_text())['spaces']['travel-planner']
assert record['spaceId']==sid and record['packageId'] and record['installedAt']
`, id)
	call("PUT", "/v1/spaces/"+id+"/data", `{"value":{"private":"keep this itinerary"}}`, 200)
	call("POST", spacemarket.Path+"/"+public+"/install", `{}`, 202)
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(call("GET", spacemarket.Path, "", 200), &view)
	if view.Installations[public].SpaceID != id {
		t.Fatal("installation identity changed after restart", view)
	}
	call("POST", spacemarket.Path+"/"+public+"/install", `{}`, 202)
	if b := call("GET", "/v1/spaces/"+id+"/data", "", 200); !strings.Contains(string(b), "keep this itinerary") {
		t.Fatal(string(b))
	}
	if b := call("GET", "/v1/spaces/"+id+"/app/"+m.account+"/styles.css", "", 200); !strings.Contains(string(b), ".workspace") {
		t.Fatal("published CSS missing")
	}
	var rows []spaces.Space
	_ = json.Unmarshal(call("GET", "/v1/spaces", "", 200), &rows)
	if len(rows) != 1 {
		t.Fatal("repeat import created duplicates", rows)
	}
}
