package accountsettings

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/internal/credentials"
	"kami/internal/modelauth"
	"kami/internal/modelsettings"
	"kami/thirdparty/openaioauth"
)

func TestSoleChatGPTConnectionDefaultsAfterSelectingModel(t *testing.T) {
	store, secrets := testStore(t)
	created := callSettings(t, store, "POST", settingsPath+"/endpoints", `{"name":"ChatGPT","authType":"oauth","provider":"openai-chatgpt"}`)
	var connection struct {
		EndpointID string `json:"endpointId"`
	}
	if created.Code != 201 || json.Unmarshal(created.Body.Bytes(), &connection) != nil {
		t.Fatal("could not create ChatGPT connection")
	}
	if store.Snapshot().Models.DefaultEndpointID != "" {
		t.Fatal("unconfigured ChatGPT connection became the default")
	}
	connectTestChatGPT(t, store, secrets, connection.EndpointID)
	for _, model := range []string{"balanced", "fast", "balanced"} {
		result := callSettings(t, store, "PATCH", settingsPath+"/endpoints/"+connection.EndpointID, `{"models":["`+model+`"]}`)
		if result.Code != 200 {
			t.Fatal(result.Body)
		}
		settings := store.Snapshot().Models
		if settings.DefaultEndpointID != connection.EndpointID || !slices.Equal(settings.Endpoints[connection.EndpointID].Models, []string{model}) {
			t.Fatal("model selection did not replace the previous choice or establish the sole default")
		}
	}
}

func connectTestChatGPT(t *testing.T, store *Store, secrets *credentials.Store, id string) {
	t.Helper()
	entry := store.Snapshot().Models.Endpoints[id]
	grant := modelauth.Grant{Provider: modelauth.Provider, Issuer: openaioauth.Issuer, ClientID: "oaiapp_default_test", Subject: "default-test", AccessToken: "test-access", RefreshToken: "test-refresh", ExpiresAt: time.Now().Add(time.Hour), Scopes: strings.Fields(openaioauth.Scopes)}
	if _, err := secrets.ModifyRecord(t.Context(), entry.CredentialKey, func(*credentials.Record) (*credentials.Record, error) { return grant.Record(), nil }); err != nil {
		t.Fatal(err)
	}
}

func TestSoleChatGPTDefaultDoesNotDependOnNoticeOrSetupOrder(t *testing.T) {
	for _, authorizeFirst := range []bool{false, true} {
		name := "choose-model-before-authorization"
		if authorizeFirst {
			name = "authorize-before-choosing-model"
		}
		t.Run(name, func(t *testing.T) {
			store, secrets := testStore(t)
			response := callSettings(t, store, "POST", settingsPath+"/endpoints", `{"name":"ChatGPT","authType":"oauth","provider":"openai-chatgpt"}`)
			var connection struct{ EndpointID string }
			if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &connection) != nil {
				t.Fatal("could not create ChatGPT connection")
			}
			if authorizeFirst {
				connectTestChatGPT(t, store, secrets, connection.EndpointID)
				if store.ModelSnapshot().Catalog.DefaultEndpointID != "" {
					t.Fatal("authorization without a chosen model must not establish a default")
				}
			}
			response = callSettings(t, store, "PATCH", settingsPath+"/endpoints/"+connection.EndpointID, `{"models":["chosen"]}`)
			if response.Code != 200 {
				t.Fatal(response.Body)
			}
			if !authorizeFirst {
				if store.ModelSnapshot().Catalog.DefaultEndpointID != "" {
					t.Fatal("an unauthorized ChatGPT connection became the default")
				}
				connectTestChatGPT(t, store, secrets, connection.EndpointID)
			}
			check := func(s *Store) {
				t.Helper()
				state := s.ModelSnapshot()
				if state.Catalog.DefaultEndpointID != connection.EndpointID || state.Catalog.Default().ModelID != "chosen" {
					t.Fatal("ready ChatGPT connection requires an unrelated settings save to become the default")
				}
				if _, err := state.Catalog.Resolve(state.Catalog.Default()); err != nil {
					t.Fatal("default ChatGPT model is not usable", err)
				}
				if s.Snapshot().Models.Endpoints[connection.EndpointID].PlanUsageNoticeAcknowledged {
					t.Fatal("test must not acknowledge the plan notice")
				}
				response := callSettings(t, s, "GET", settingsPath, "")
				var view struct{ DefaultEndpointID string }
				if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &view) != nil || view.DefaultEndpointID != connection.EndpointID {
					t.Fatal("public model settings do not expose the automatic default")
				}
			}
			check(store)
			reopened, err := Open(store.path, "alice", secrets)
			if err != nil {
				t.Fatal(err)
			}
			check(reopened)
		})
	}
}

func TestChatGPTAutomaticDefaultPreservesMultipleConnectionChoice(t *testing.T) {
	store, secrets := testStore(t)
	for range 2 {
		response := callSettings(t, store, "POST", settingsPath+"/endpoints", `{"name":"ChatGPT","authType":"oauth","provider":"openai-chatgpt","models":["chosen"]}`)
		var connection struct{ EndpointID string }
		if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &connection) != nil {
			t.Fatal("could not create ChatGPT connection")
		}
		if len(store.Snapshot().Models.Endpoints) == 2 {
			connectTestChatGPT(t, store, secrets, connection.EndpointID)
		}
	}
	if store.ModelSnapshot().Catalog.DefaultEndpointID != "" {
		t.Fatal("multiple connections require an explicit default choice")
	}
}

func TestOAuthConnectionStorageAndPublicProjection(t *testing.T) {
	store, secrets := testStore(t)
	apiID := addEndpoint(t, store)
	result := callSettings(t, store, "POST", settingsPath+"/endpoints", `{"name":"ChatGPT","authType":"oauth","provider":"openai-chatgpt"}`)
	if result.Code != 201 {
		t.Fatalf("create OAuth: %d %s", result.Code, result.Body)
	}
	var created struct {
		EndpointID string `json:"endpointId"`
	}
	_ = json.Unmarshal(result.Body.Bytes(), &created)
	data := store.Snapshot()
	entry := data.Models.Endpoints[created.EndpointID]
	if data.Models.OAuthHostID == "" || data.Models.DefaultEndpointID != apiID || entry.CredentialKey != "model/oauth-"+created.EndpointID || len(entry.Models) != 0 {
		t.Fatal("OAuth config or default changed incorrectly")
	}
	if r, _ := secrets.ReadRecord(entry.CredentialKey); r != nil {
		t.Fatal("creation stored a placeholder grant")
	}
	g := modelauth.Grant{Provider: modelauth.Provider, Issuer: openaioauth.Issuer, ClientID: "oaiapp_test", Subject: "account-subject", Email: "user@example.test", AccessToken: "private-access", RefreshToken: "private-refresh", IDToken: "private-id", TokenType: "Bearer", ExpiresAt: time.Now().Add(time.Hour), Scopes: strings.Fields(openaioauth.Scopes)}
	if _, e := secrets.ModifyRecord(t.Context(), entry.CredentialKey, func(*credentials.Record) (*credentials.Record, error) { return g.Record(), nil }); e != nil {
		t.Fatal(e)
	}
	result = callSettings(t, store, "PATCH", settingsPath+"/endpoints/"+created.EndpointID, `{"name":"Renamed","models":["visible"],"planUsageNoticeAcknowledged":true}`)
	if result.Code != 200 {
		t.Fatal(result.Body)
	}
	data = store.Snapshot()
	if data.Models.DefaultEndpointID != apiID {
		t.Fatal("selecting a ChatGPT model replaced another connection's default")
	}
	updated := data.Models.Endpoints[created.EndpointID]
	if updated.AuthType != modelsettings.OAuthAuth || updated.Provider != modelauth.Provider || updated.CredentialKey != entry.CredentialKey || data.Models.OAuthHostID != store.Snapshot().Models.OAuthHostID || !updated.PlanUsageNoticeAcknowledged {
		t.Fatal("editing lost OAuth fields")
	}
	body, e := os.ReadFile(store.path)
	if e != nil {
		t.Fatal(e)
	}
	for _, secret := range []string{"private-access", "private-refresh", "private-id", "account-subject", "oaiapp_test"} {
		if strings.Contains(string(body), secret) {
			t.Fatal("credential leaked into account JSON")
		}
	}
	public := callSettings(t, store, "GET", settingsPath, "")
	for _, secret := range []string{"private-access", "private-refresh", "private-id", "account-subject", "oaiapp_test", entry.CredentialKey} {
		if strings.Contains(public.Body.String(), secret) {
			t.Fatal("credential leaked into public projection")
		}
	}
	if !strings.Contains(public.Body.String(), `"connectionStatus":"connected"`) {
		t.Fatal("connected state missing")
	}
	reopened, e := Open(store.path, "alice", secrets)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := reopened.ModelSnapshot().Catalog.Resolve(modelsettings.Selection{EndpointID: created.EndpointID, ModelID: "visible"}); e != nil {
		t.Fatalf("persisted OAuth was not routable: %v", e)
	}
	for _, patch := range []string{`{"authType":"api-key"}`, `{"baseUrl":"https://evil.example/v1"}`, `{"apiKey":"unexpected"}`, `{"protocol":"anthropic_messages"}`} {
		if r := callSettings(t, store, "PATCH", settingsPath+"/endpoints/"+created.EndpointID, patch); r.Code != 400 {
			t.Fatal("OAuth accepted arbitrary credential route")
		}
	}
	before, _ := secrets.ReadRecord(entry.CredentialKey)
	if r := callSettings(t, store, "PATCH", settingsPath+"/endpoints/"+apiID, `{"name":"API renamed"}`); r.Code != 200 {
		t.Fatal(r.Body)
	}
	after, _ := secrets.ReadRecord(entry.CredentialKey)
	if string(before.Payload) != string(after.Payload) {
		t.Fatal("editing another endpoint changed grant")
	}
}
