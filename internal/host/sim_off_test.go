//go:build !sim

package host

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kami/harness/agent"
	"kami/harness/skills"
	"kami/harness/tools"
	"kami/internal/config"
	"kami/internal/httpapi"

	"github.com/google/uuid"
)

// The handlers are put together as in run. sim/tests/test_host.py looks at the
// built program as well.
func TestOrdinaryHostHasNoSimulatorRoutes(t *testing.T) {
	f := newBackgroundFixture(t, t.TempDir(), uuid.NewString(), "http://127.0.0.1:0")
	base := httpapi.NewNativeHostHTTP(f.native, httpapi.NativeWorkerHTTPOptions{})
	account := &hostAccountHTTP{native: f.native, models: f.models, background: f.b, base: base}
	sim, err := openSimulation()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(httpapi.Authenticate("token", sim.serve(account, driven{native: f.native})))
	defer server.Close()
	ask := func(method, path string) int {
		request, _ := http.NewRequest(method, server.URL+path, strings.NewReader("{}"))
		request.Header.Set("Authorization", "Bearer token")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	if status := ask("GET", "/v1/sessions"); status != 200 {
		t.Fatalf("the Host does not answer at all: %d", status)
	}
	for _, route := range []string{"", "clock", "policy", "items", "idle", "context", "chats", "approvals", "failures", "inbox", "worker"} {
		for _, method := range []string{"GET", "POST", "PUT"} {
			if status := ask(method, "/internal/sim/"+route); status != 404 {
				t.Errorf("%s %s answered %d", method, route, status)
			}
		}
	}
}

// anyWeb stands for the web tools, which are only handed on here.
type anyWeb struct {
	tools.WebFetcher
	tools.WebSearcher
}

func TestOrdinaryHostIgnoresTheSimulator(t *testing.T) {
	for _, name := range []string{"KAMI_SIM_DATA", "KAMI_SIM_STATE", "KAMI_SIM_TIME", "KAMI_SIM_PORT"} {
		t.Setenv(name, "/elsewhere")
	}
	t.Setenv("KAMI_SIM_PRESENT", "off")
	sim, err := openSimulation()
	if err != nil {
		t.Fatal(err)
	}
	want := place{data: config.DataRoot, agentsHome: skills.UserAgentsHome, searchIndex: "/var/lib/kami/session-search.sqlite", listen: config.HostListen}
	if where := sim.place(); where != want {
		t.Errorf("%+v", where)
	}
	if sim.record(http.DefaultTransport) != http.DefaultTransport {
		t.Error("model requests do not go straight to the model")
	}
	if fetch, search := sim.web(anyWeb{}, anyWeb{}); fetch == nil || search == nil {
		t.Error("the web tools are gone")
	}
	if sim.google() != nil {
		t.Error("Google does not answer for itself")
	}
	if sections := sim.sections("chat", []agent.RuntimeContextSection{{Name: "a"}}); len(sections) != 1 {
		t.Errorf("%+v", sections)
	}
}
