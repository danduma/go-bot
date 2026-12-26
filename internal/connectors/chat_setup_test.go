package connectors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"kami/thirdparty/accounts"
)

func setupChatFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.options.Chat = &ChatOptions{Resolve: func(context.Context, string, string) (ChatRequest, error) {
		return ChatRequest{Service: "google", Continuation: "Find synthetic meeting"}, nil
	}}
	if _, err := f.StartChat(t.Context(), "owner", "card"); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestChatGoogleSetupChecksPersistAndReachSignIn(t *testing.T) {
	f := setupChatFixture(t)
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-cloud-token" {
			t.Error("missing temporary Cloud authorization")
		}
		if r.URL.Host == "cloudresourcemanager.googleapis.com" {
			_, _ = w.Write([]byte(`{"name":"projects/123","projectId":"synthetic-project","state":"ACTIVE"}`))
		} else if r.URL.Host == "serviceusage.googleapis.com" {
			_, _ = w.Write([]byte(`{"state":"ENABLED"}`))
		} else {
			t.Errorf("unexpected request: %s", r.URL)
			w.WriteHeader(500)
		}
	})
	flow, err := f.CheckChat(t.Context(), "owner", "card", ChatCheck{Step: "project", Values: map[string]string{"projectId": "synthetic-project", "cloudAccessToken": "synthetic-cloud-token"}})
	if err != nil || flow.Step != "personal" {
		t.Fatalf("project: %+v %v", flow, err)
	}
	f.web.mu.Lock()
	calls := append([]string{}, f.web.calls...)
	f.web.mu.Unlock()
	if len(calls) != 2 { // The card asks for mail only.
		t.Fatalf("project checks: %v", calls)
	}
	for _, api := range googleSetupAPIs["mail"] {
		found := false
		for _, call := range calls {
			if call == "GET serviceusage.googleapis.com/v1/projects/123/services/"+api {
				found = true
			}
		}
		if !found {
			t.Errorf("API not checked: %s", api)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	f.options.Chat = &ChatOptions{Resolve: func(context.Context, string, string) (ChatRequest, error) {
		return ChatRequest{Service: "google", Continuation: "Find synthetic meeting"}, nil
	}}
	flow, err = f.ReadChat(t.Context(), "owner", "card")
	if err != nil || flow.Step != "personal" {
		t.Fatalf("restart: %+v %v", flow, err)
	}
	if _, err := f.CheckChat(t.Context(), "owner", "card", ChatCheck{Step: "personal"}); err == nil {
		t.Fatal("missing confirmation accepted")
	}
	flow, err = f.CheckChat(t.Context(), "owner", "card", ChatCheck{Step: "personal", Values: map[string]string{"confirmation": "true"}})
	if err != nil || flow.Step != "credentials" {
		t.Fatalf("personal: %+v %v", flow, err)
	}
	if _, err := f.CheckChat(t.Context(), "owner", "card", ChatCheck{Step: "credentials", Values: map[string]string{"desktopJSON": `{"web":{}}`}}); err == nil {
		t.Fatal("Web client accepted")
	}
	flow, err = f.ReadChat(t.Context(), "owner", "card")
	if err != nil || flow.Step != "credentials" || flow.ConnectionID != "" {
		t.Fatalf("bad credentials advanced: %+v %v", flow, err)
	}
	if len(flow.Fields) != 1 || flow.Fields[0].ID != "desktopJSON" {
		t.Fatalf("the JSON already holds the ID and secret: %+v", flow.Fields)
	}
	values := map[string]string{"desktopJSON": `{"installed":{"project_id":"synthetic-project","client_id":"123-synthetic.apps.googleusercontent.com","client_secret":"synthetic-secret"}}`}
	for range 2 {
		flow, err = f.CheckChat(t.Context(), "owner", "card", ChatCheck{Step: "credentials", Values: values})
		if err != nil || flow.Status != "signin" || flow.ConnectionID == "" {
			t.Fatalf("credentials: %+v %v", flow, err)
		}
	}
	list, err := f.store.connections()
	if err != nil || len(list) != 1 || list[0].Access != Ask || len(list[0].Changes) != 0 || !slices.Equal(list[0].Parts, []string{"mail"}) || list[0].Shell {
		t.Fatalf("connections: %+v %v", list, err)
	}
	var project string
	if err := f.store.db.QueryRow("SELECT project FROM connector_chat_setup WHERE session='owner' AND call='card'").Scan(&project); err != nil || project != "synthetic-project" {
		t.Fatal(project, err)
	}
}

func TestChatGoogleSetupFailuresKeepCurrentStep(t *testing.T) {
	f := setupChatFixture(t)
	for _, state := range []string{"DISABLED", "permission-denied", "network"} {
		f.web.set(func(w http.ResponseWriter, r *http.Request) {
			if state == "network" {
				w.WriteHeader(503)
				return
			}
			if state == "permission-denied" {
				w.WriteHeader(403)
				return
			}
			if r.URL.Host == "cloudresourcemanager.googleapis.com" {
				_, _ = w.Write([]byte(`{"name":"projects/123","projectId":"synthetic-project","state":"ACTIVE"}`))
				return
			}
			_, _ = w.Write([]byte(`{"state":"DISABLED"}`))
		})
		if _, err := f.CheckChat(t.Context(), "owner", "card", ChatCheck{Step: "project", Values: map[string]string{"projectId": "synthetic-project", "cloudAccessToken": "temporary"}}); err == nil {
			t.Fatalf("accepted %s", state)
		}
		flow, err := f.ReadChat(t.Context(), "owner", "card")
		if err != nil || flow.Step != "project" {
			t.Fatalf("failure advanced: %+v %v", flow, err)
		}
	}
	if _, err := f.CheckChat(t.Context(), "owner", "card", ChatCheck{Step: "credentials"}); err == nil {
		t.Fatal("out-of-order step accepted")
	}
}

// Someone who already has a client only pastes its file, once. Google is not asked
// about their project, and no Cloud token is needed.
func TestChatGoogleAcceptsExistingDesktopClient(t *testing.T) {
	for name, raw := range map[string]string{
		"downloaded":      `{"installed":{"project_id":"synthetic-project","client_id":"123-synthetic.apps.googleusercontent.com","client_secret":"synthetic-secret"}}`,
		"without project": `{"installed":{"client_id":"123-synthetic.apps.googleusercontent.com","client_secret":"synthetic-secret"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := setupChatFixture(t)
			f.web.set(func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("unexpected request: %s", r.URL)
				w.WriteHeader(500)
			})
			if _, err := f.CheckChat(t.Context(), "owner", "card", ChatCheck{Step: "project", Values: map[string]string{"desktopJSON": `{"web":{}}`}}); err == nil {
				t.Fatal("Web client accepted")
			}
			flow, err := f.ReadChat(t.Context(), "owner", "card")
			if err != nil || flow.Step != "project" || flow.ConnectionID != "" || flow.Error == "" {
				t.Fatalf("bad JSON advanced: %+v %v", flow, err)
			}
			if first := flow.Fields[0]; first.ID != "desktopJSON" || !first.Optional || !first.Secret {
				t.Fatalf("existing client not offered: %+v", flow.Fields)
			}
			// The second submission stands for a retry after a lost response.
			for range 2 {
				flow, err = f.CheckChat(t.Context(), "owner", "card", ChatCheck{Step: "project", Values: map[string]string{"desktopJSON": raw}})
				if err != nil || flow.Status != "signin" || flow.ConnectionID == "" || flow.Error != "" {
					t.Fatalf("existing client: %+v %v", flow, err)
				}
			}
			list, err := f.store.connections()
			if err != nil || len(list) != 1 || list[0].Access != Ask || list[0].Shell {
				t.Fatalf("connections: %+v %v", list, err)
			}
			service, _ := accounts.Find("google")
			saved, err := f.values(list[0], service)
			if err != nil || saved["clientId"] != "123-synthetic.apps.googleusercontent.com" || saved["clientSecret"] != "synthetic-secret" || len(saved) != 2 || list[0].Values["clientSecret"] != "" {
				t.Fatalf("saved credentials: %v", err)
			}
		})
	}
}

func TestDesktopClientValidation(t *testing.T) {
	const good = `{"installed":{"project_id":"synthetic-project","client_id":"123-synthetic.apps.googleusercontent.com","client_secret":"synthetic-secret"}}`
	for _, raw := range []string{`{}`, `{"web":{}}`, `{"installed":{"project_id":"synthetic-project"}}`, `{"installed":{"client_id":"id-only"}}`, `invalid`} {
		for _, project := range []string{"", "synthetic-project"} {
			if _, err := googleDesktopValues(project, map[string]string{"desktopJSON": raw}); err == nil {
				t.Fatalf("accepted %s", raw)
			}
		}
	}
	for _, project := range []string{"", "synthetic-project"} {
		values, err := googleDesktopValues(project, map[string]string{"desktopJSON": good})
		if err != nil || len(values) != 2 || values["clientId"] != "123-synthetic.apps.googleusercontent.com" || values["clientSecret"] != "synthetic-secret" {
			t.Fatal(values, err)
		}
	}
	if _, err := googleDesktopValues("other-project", map[string]string{"desktopJSON": good}); err == nil {
		t.Fatal("client from another project accepted after checking one")
	}
}

func TestChatCheckHTTPResolvesSavedCard(t *testing.T) {
	f := newFixture(t)
	f.options.Chat = &ChatOptions{Resolve: func(context.Context, string, string) (ChatRequest, error) { return ChatRequest{}, ErrNotFound }}
	w := httptest.NewRecorder()
	f.Handler().ServeHTTP(w, httptest.NewRequest("POST", Path+"/chat/unknown/card/check", strings.NewReader(`{"step":"project","values":{}}`)))
	if w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
}
