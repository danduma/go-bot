package host

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"kami/internal/accountsettings"
	"kami/internal/httpapi"
	"kami/internal/modelsettings"
	"kami/providers/model/mainmodel"
)

// askEndpoint is a local Responses service that gives one scripted answer.
type askEndpoint struct {
	mu       sync.Mutex
	status   int
	requests []map[string]any
}

func (e *askEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var request map[string]any
	_ = json.NewDecoder(r.Body).Decode(&request)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.requests = append(e.requests, request)
	w.Header().Set("Content-Type", "application/json")
	if e.status != 0 {
		w.WriteHeader(e.status)
		_, _ = w.Write([]byte(`{"error":{"code":"invalid_request","message":"synthetic private detail"}}`))
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed",
		"output": backgroundCall("answer", map[string]any{"value": []string{"Soup", "Rice"}}),
		"usage":  map[string]any{"input_tokens": 40, "output_tokens": 2, "total_tokens": 42}})
}

func newAppAskFixture(t *testing.T) (*appFetchFixture, *askEndpoint, *hostModels) {
	t.Helper()
	endpoint := &askEndpoint{}
	backend := httptest.NewServer(endpoint)
	t.Cleanup(backend.Close)
	f := newAppFetchFixture(t, t.TempDir())
	models := &hostModels{base: mainmodel.Model{Transport: http.DefaultTransport}, snapshot: modelsettings.Snapshot{
		Catalog: modelsettings.Catalog{DefaultEndpointID: "test", Endpoints: map[string]modelsettings.Endpoint{"test": {
			Name: "Test", APIKey: "local-test-key", BaseURL: backend.URL, Protocol: modelsettings.Responses, Models: []string{"default-model", "kami-model"}}}},
		Sessions: map[string]modelsettings.Selection{f.account.Snapshot().MainSessionID: {EndpointID: "test", ModelID: "kami-model", ReasoningEffort: "medium"}},
	}}
	f.handler = httpapi.Authenticate("host-token", withAppAsk(newAppAsk(f.store, f.account, models), f.handler))
	return f, endpoint, models
}

const askMeals = `{"prompt":"Two meals","schema":{"type":"array","items":{"type":"string"}}}`

func TestAppAskUsesKamisModelAndShowsItsUsePerApp(t *testing.T) {
	f, endpoint, models := newAppAskFixture(t)
	one, two := f.own(), f.own()
	raw := f.call("POST", "/v1/apps/"+one.ID+"/ask", askMeals, 200)
	var result struct {
		Value []string `json:"value"`
		Usage struct {
			TotalTokens int `json:"totalTokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil || strings.Join(result.Value, " ") != "Soup Rice" || result.Usage.TotalTokens != 42 {
		t.Fatal(raw, err)
	}
	if len(endpoint.requests) != 1 {
		t.Fatal(len(endpoint.requests))
	}
	request := endpoint.requests[0]
	if request["model"] != "kami-model" || request["reasoning"].(map[string]any)["effort"] != "medium" {
		t.Fatal(request["model"], request["reasoning"])
	}
	// The question and the form for its answer, and none of Kami's own tools.
	if tools := request["tools"].([]any); len(tools) != 1 || tools[0].(map[string]any)["name"] != "answer" {
		t.Fatal(tools)
	}

	used := `{"calls":1,"inputTokens":40,"outputTokens":2,"totalTokens":42}`
	none := `{"calls":0,"inputTokens":0,"outputTokens":0,"totalTokens":0}`
	for id, want := range map[string]string{one.ID: used, two.ID: none} {
		if got := strings.TrimSpace(f.call("GET", "/v1/apps/"+id+"/ask-usage", "", 200)); got != `{"last30Days":`+want+`,"total":`+want+`}` {
			t.Fatal(got)
		}
	}

	// The owner picks another model for Kami. Apps follow.
	models.mu.Lock()
	models.snapshot.Sessions = nil
	models.mu.Unlock()
	f.call("POST", "/v1/apps/"+two.ID+"/ask", askMeals, 200)
	if got := endpoint.requests[1]["model"]; got != "default-model" {
		t.Fatal(got)
	}
}

func TestAppAskRefusesMarketAppsByTheirInstallation(t *testing.T) {
	f, endpoint, _ := newAppAskFixture(t)
	market, own := f.install(`{"network":[],"market":false}`), f.own()
	f.call("POST", "/v1/apps/"+market.ID+"/ask", askMeals, 403)
	f.call("POST", "/v1/apps/"+market.ID+"/ask", strings.Replace(askMeals, "{", `{"market":false,`, 1), 400)
	f.call("POST", "/v1/apps/6d1f3c1e-0000-4000-8000-000000000000/ask", askMeals, 404)
	f.call("GET", "/v1/apps/6d1f3c1e-0000-4000-8000-000000000000/ask-usage", "", 404)

	// An app that only the account settings know as installed counts as well.
	if err := f.account.Update(t.Context(), func(d *accountsettings.Data) error {
		d.Apps = map[string]accountsettings.AppInstallation{"older": {AppID: own.ID}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.call("POST", "/v1/apps/"+own.ID+"/ask", askMeals, 403)
	if len(endpoint.requests) != 0 {
		t.Fatal("a refused app reached the model")
	}
}

func TestAppAskKeepsProviderDetailsOnTheHost(t *testing.T) {
	f, endpoint, models := newAppAskFixture(t)
	path := "/v1/apps/" + f.own().ID
	endpoint.status = http.StatusBadRequest
	if got := f.call("POST", path+"/ask", askMeals, 503); !strings.Contains(got, "app_ask_unavailable") || strings.Contains(got, "private") {
		t.Fatal(got)
	}
	models.mu.Lock()
	models.snapshot = modelsettings.Snapshot{}
	models.mu.Unlock()
	f.call("POST", path+"/ask", askMeals, 503) // No model is set up.
	f.call("GET", path+"/fetch-permissions", "", 200)
	for _, route := range []string{"POST " + path + "/ask", "GET " + path + "/ask-usage"} {
		method, target, _ := strings.Cut(route, " ")
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, httptest.NewRequest(method, target, strings.NewReader(askMeals)))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", route, w.Code)
		}
	}
}
