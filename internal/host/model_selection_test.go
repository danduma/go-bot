package host

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"go-bot/harness/agent"
	"go-bot/internal/modelsettings"
	"go-bot/providers/model/mainmodel"
)

func TestEngineSessionReservesDefaultOnceAndPreservesInvalidSelection(t *testing.T) {
	account, _ := hostTestAccount(t)
	models := &hostModels{account: account}
	id, endpoint := uuid.NewString(), uuid.NewString()
	if err := models.reserve(id); !errors.Is(err, modelsettings.ErrUnconfigured) {
		t.Fatalf("unconfigured: %v", err)
	}
	err := account.ChangeModels(context.Background(), func(state *modelsettings.Snapshot) error {
		state.Catalog.DefaultEndpointID = endpoint
		state.Catalog.Endpoints[endpoint] = modelsettings.Endpoint{BaseURL: "https://engine.example", APIKey: "fixture-key", Models: []string{"first", "second"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var changes atomic.Int32
	stop := account.Subscribe(func() { changes.Add(1); models.refresh() })
	defer stop()
	if err := models.reserve(id); err != nil {
		t.Fatal(err)
	}
	if got := account.ModelSnapshot().Sessions[id]; got.EndpointID != endpoint || got.ModelID != "first" {
		t.Fatalf("default not bound: %+v", got)
	}
	for range 3 {
		if err := models.reserve(id); err != nil {
			t.Fatal(err)
		}
	}
	if changes.Load() != 1 {
		t.Fatal("readiness probes rewrote account settings")
	}
	if _, err := models.route(id); err != nil {
		t.Fatal("bound engine session cannot resolve its model", err)
	}
	if err := account.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		state.Catalog.Endpoints[endpoint] = modelsettings.Endpoint{BaseURL: "https://engine.example", APIKey: "fixture-key", Models: []string{"second"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := models.reserve(id); !errors.Is(err, modelsettings.ErrUnavailable) {
		t.Fatalf("removed model silently replaced: %v", err)
	}
	if account.ModelSnapshot().Sessions[id].ModelID != "first" {
		t.Fatal("existing selection overwritten")
	}
}

func TestBackgroundRouteFollowsMainModelChangesAndUsesDefaultOnlyWhenAbsent(t *testing.T) {
	models := hostModels{snapshot: modelsettings.Snapshot{
		Catalog: modelsettings.Catalog{DefaultEndpointID: "default", Endpoints: map[string]modelsettings.Endpoint{
			"default": {BaseURL: "https://default.example", APIKey: "test", Models: []string{"default-model"}},
			"main":    {BaseURL: "https://main.example", APIKey: "test", Models: []string{"first", "second"}},
		}},
		Sessions: map[string]modelsettings.Selection{},
	}}
	check := func(provider, model string) {
		t.Helper()
		route, err := models.backgroundRoute("main-session")
		if err != nil || route.Route.Provider != provider || route.Route.Model != model {
			t.Fatalf("unexpected background model: %+v (%v)", route.Route, err)
		}
	}
	check("default", "default-model")
	models.snapshot.Sessions["main-session"] = modelsettings.Selection{EndpointID: "main", ModelID: "first"}
	check("main", "first")
	models.snapshot.Sessions["main-session"] = modelsettings.Selection{EndpointID: "main", ModelID: "second"}
	check("main", "second")
	models.snapshot.Sessions["main-session"] = modelsettings.Selection{EndpointID: "main", ModelID: "removed"}
	if _, err := models.backgroundRoute("main-session"); !errors.Is(err, modelsettings.ErrUnavailable) {
		t.Fatalf("unavailable main selection must not silently use another model: %v", err)
	}
	delete(models.snapshot.Sessions, "main-session")
	check("default", "default-model")
}

func TestHostExplicitModelSelectionUsesOnlyTheConfiguredEndpointAndProtocol(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var input struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/responses-api/responses" && input.Model == "second" && r.Header.Get("Authorization") == "Bearer responses-fixture" {
			_, _ = w.Write([]byte(`{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"responses selected"}]}]}`))
			return
		}
		if r.URL.Path == "/anthropic-api/messages" && input.Model == "third" && r.Header.Get("x-api-key") == "anthropic-fixture" {
			_, _ = w.Write([]byte(`{"id":"reply","type":"message","role":"assistant","content":[{"type":"text","text":"anthropic selected"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
			return
		}
		t.Error("selection reached a different endpoint, model or authentication mode", r.URL.Path, input.Model)
		http.Error(w, "wrong selection", 400)
	}))
	defer server.Close()
	models := hostModels{base: mainmodel.Model{Transport: server.Client().Transport}, snapshot: modelsettings.Snapshot{Catalog: modelsettings.Catalog{
		DefaultEndpointID: "responses",
		Endpoints: map[string]modelsettings.Endpoint{
			"responses": {BaseURL: server.URL + "/responses-api", APIKey: "responses-fixture", Protocol: modelsettings.Responses, Models: []string{"first", "second"}},
			"anthropic": {BaseURL: server.URL + "/anthropic-api", APIKey: "anthropic-fixture", Protocol: modelsettings.AnthropicMessages, Models: []string{"third"}},
		},
	}}}
	for _, row := range []struct{ provider, model, answer string }{{"responses", "second", "responses selected"}, {"anthropic", "third", "anthropic selected"}} {
		route := agent.ModelRoute{Provider: row.provider, Model: row.model}
		model, err := models.selected(t.Context(), route)
		if err != nil {
			t.Fatal(err)
		}
		result, err := model.Complete(agent.WithModelRoute(t.Context(), route), []agent.Message{{Role: "user", Content: "hello"}}, nil)
		if err != nil || result.Content != row.answer {
			t.Fatal("Host did not use the selected endpoint's actual adapter", result.Content, err)
		}
	}
	for _, route := range []agent.ModelRoute{{Provider: "unknown", Model: "second"}, {Provider: "responses", Model: "not-configured"}, {}} {
		if _, err := models.selected(t.Context(), route); err == nil {
			t.Fatal("an unavailable SDK route fell back to the default model", route)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("unavailable selection reached a remote service", calls.Load())
	}
}

func TestModelRoutesCarryChatEffortThenEndpointDefault(t *testing.T) {
	models := hostModels{snapshot: modelsettings.Snapshot{
		Catalog: modelsettings.Catalog{DefaultEndpointID: "main", Endpoints: map[string]modelsettings.Endpoint{
			"main": {BaseURL: "https://main.example", APIKey: "test", Models: []string{"model"}, ReasoningEffort: "low"},
		}},
		Sessions: map[string]modelsettings.Selection{
			"inherits":  {EndpointID: "main", ModelID: "model"},
			"overrides": {EndpointID: "main", ModelID: "model", ReasoningEffort: "high"},
		},
	}}
	for session, want := range map[string]string{"inherits": "low", "overrides": "high"} {
		route, err := models.route(session)
		if err != nil || route.Route.ReasoningEffort != want {
			t.Fatalf("%s: got %q, want %q (%v)", session, route.Route.ReasoningEffort, want, err)
		}
	}
	if route, err := models.backgroundRoute("absent"); err != nil || route.Route.ReasoningEffort != "low" {
		t.Fatalf("background: %+v (%v)", route.Route, err)
	}
}
