package host

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/golang-jwt/jwt/v5"
	"io"
	"kami/harness/agent"
	"kami/internal/modelsettings"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kami/internal/authorization"
	"kami/internal/credentials"
	"kami/internal/modelauth"
	"kami/thirdparty/openaioauth"
)

func modelOAuthTestHTTP(t *testing.T, remote *openaioauth.Client) *hostAccountHTTP {
	h, _ := newModelOAuthFixture(t, remote)
	return h
}
func newModelOAuthFixture(t *testing.T, remote *openaioauth.Client) (*hostAccountHTTP, *credentials.Store) {
	t.Helper()
	store, secrets := hostTestAccount(t)
	service := authorization.New(secrets)
	manager := modelauth.New(secrets, service, remote)
	t.Cleanup(manager.Close)
	models := &hostModels{account: store, oauth: manager}
	models.refresh()
	surface := authorization.NewScopedSurface(t.Context(), service, func() { models.refresh() }, func(key string) bool { return strings.HasPrefix(key, "model/") })
	t.Cleanup(surface.Close)
	return &hostAccountHTTP{store: store, models: models, oauth: manager, modelSurface: surface}, secrets
}

func TestNewChatInheritsSoleAuthorizedChatGPTModelWithoutAcknowledgingNotice(t *testing.T) {
	h, secrets := newModelOAuthFixture(t, nil)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/settings/models/endpoints", strings.NewReader(`{"name":"ChatGPT","authType":"oauth","provider":"openai-chatgpt","models":["chosen"]}`)))
	var connection struct{ EndpointID string }
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &connection) != nil {
		t.Fatalf("create ChatGPT connection: %d %s", response.Code, response.Body)
	}
	entry := h.store.Snapshot().Models.Endpoints[connection.EndpointID]
	grant := modelauth.Grant{Provider: modelauth.Provider, Issuer: openaioauth.Issuer, ClientID: "oaiapp_session_test", Subject: "session-test", AccessToken: "test-access", RefreshToken: "test-refresh", ExpiresAt: time.Now().Add(time.Hour), Scopes: strings.Fields(openaioauth.Scopes)}
	if _, err := secrets.ModifyRecord(t.Context(), entry.CredentialKey, func(*credentials.Record) (*credentials.Record, error) { return grant.Record(), nil }); err != nil {
		t.Fatal(err)
	}
	h.base = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct{ SessionID string }
		if r.URL.Path != "/internal/host/sessions" || json.NewDecoder(r.Body).Decode(&input) != nil || input.SessionID == "" {
			t.Fatal("request did not reach Host session creation")
		}
		state := h.store.ModelSnapshot()
		if selected := state.Sessions[input.SessionID]; selected.EndpointID != connection.EndpointID || selected.ModelID != "chosen" {
			t.Fatal("new chat did not inherit the ChatGPT model", selected)
		}
		settingsJSON(w, http.StatusCreated, map[string]string{"sessionId": input.SessionID})
	})
	for _, body := range []string{"", "{}"} {
		response = httptest.NewRecorder()
		h.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/sessions", strings.NewReader(body)))
		if response.Code != http.StatusCreated {
			t.Fatalf("ChatGPT new chat: %d %s", response.Code, response.Body)
		}
	}
	settings := h.store.Snapshot().Models
	if settings.DefaultEndpointID != connection.EndpointID || settings.Endpoints[connection.EndpointID].PlanUsageNoticeAcknowledged {
		t.Fatal("creating a chat failed to persist the default or changed notice acknowledgment")
	}
}

func TestModelOAuthHTTPCreateStartCancelAndDelete(t *testing.T) {
	h := modelOAuthTestHTTP(t, nil)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	result := call("POST", "/v1/settings/models/endpoints", `{"authType":"oauth","provider":"openai-chatgpt","name":"Personal"}`)
	if result.Code != 201 {
		t.Fatalf("create: %s", result.Body)
	}
	var created struct {
		EndpointID string `json:"endpointId"`
	}
	_ = json.Unmarshal(result.Body.Bytes(), &created)
	endpoint := "/v1/settings/models/endpoints/" + created.EndpointID
	result = call("POST", endpoint+"/authorization", "")
	if result.Code != 202 {
		t.Fatalf("start: %d %s", result.Code, result.Body)
	}
	var attempt authorization.View
	_ = json.Unmarshal(result.Body.Bytes(), &attempt)
	if attempt.Key != created.EndpointID {
		t.Fatal("internal credential reference leaked")
	}
	deadline := time.Now().Add(time.Second)
	for len(attempt.Prompts) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("prompt not ready")
		}
		time.Sleep(time.Millisecond)
		result = call("GET", "/v1/settings/models/authorization/"+attempt.ID, "")
		_ = json.Unmarshal(result.Body.Bytes(), &attempt)
	}
	if attempt.Prompts[0].Loopback.RedirectURI != openaioauth.RedirectURI {
		t.Fatal("wrong native redirect")
	}
	result = call("GET", "/v1/settings/models/authorization", "")
	if strings.Contains(result.Body.String(), "model/oauth-") {
		t.Fatal("credential key leaked in authorization list")
	}
	result = call("POST", "/v1/settings/models/authorization/"+attempt.ID+"/cancel", "")
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"status":"cancelled"`) {
		t.Fatalf("cancel: %d %s", result.Code, result.Body)
	}
	result = call("DELETE", endpoint, "")
	if result.Code != 200 {
		t.Fatalf("delete: %d", result.Code)
	}
	result = call("POST", endpoint+"/authorization", "")
	if result.Code != http.StatusNotFound {
		t.Fatal("deleted connection authorized again")
	}
}

// The browser smoke fixture exchanges signed local tokens through the real Host
// flow. The synthetic authorization code carries the login nonce and PKCE hash.
func fakeModelOAuthProvider(t *testing.T) *openaioauth.Client {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "qa", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(private.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(private.E)).Bytes())}}})
		case "/token":
			_ = r.ParseForm()
			nonce := ""
			clientID := r.Form.Get("client_id")
			if r.Form.Get("grant_type") == "authorization_code" {
				code, _ := base64.RawURLEncoding.DecodeString(r.Form.Get("code"))
				var payload struct{ Nonce, Challenge string }
				if json.Unmarshal(code, &payload) != nil {
					w.WriteHeader(400)
					return
				}
				digest := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
				if payload.Challenge != base64.RawURLEncoding.EncodeToString(digest[:]) {
					w.WriteHeader(400)
					return
				}
				nonce = payload.Nonce
			}
			claims := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": server.URL, "aud": clientID, "sub": "qa-user", "email": "qa@example.test", "nonce": nonce, "exp": time.Now().Add(time.Hour).Unix()})
			claims.Header["kid"] = "qa"
			signed, _ := claims.SignedString(private)
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "qa-access", "refresh_token": "qa-refresh", "id_token": signed, "token_type": "Bearer", "expires_in": 3600, "scope": openaioauth.Scopes})
		case "/models":
			_, _ = w.Write([]byte(`{"models":[{"slug":"qa-balanced","display_name":"Balanced","visibility":"list"},{"slug":"qa-fast","display_name":"Fast","visibility":"list"}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	remote := openaioauth.New()
	remote.AuthorizeURL = "https://openai.example.test/authorize"
	remote.Issuer = server.URL
	remote.TokenURL = server.URL + "/token"
	remote.JWKSURL = server.URL + "/keys"
	remote.ModelsURL = server.URL + "/models"
	return remote
}

type modelOAuthTransportFunc func(*http.Request) (*http.Response, error)

func (f modelOAuthTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestOAuthTitleUsesSelectedConnectionAndAggregatesSSE(t *testing.T) {
	h, secrets := newModelOAuthFixture(t, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/settings/models/endpoints", strings.NewReader(`{"name":"ChatGPT","authType":"oauth","provider":"openai-chatgpt"}`)))
	var created struct {
		EndpointID string `json:"endpointId"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	entry := h.store.Snapshot().Models.Endpoints[created.EndpointID]
	// Save through authorization's provider, as successful login does.
	grant := modelauth.Grant{Provider: modelauth.Provider, Issuer: openaioauth.Issuer, ClientID: "oaiapp_title", Subject: "qa-subject", AccessToken: "title-access", RefreshToken: "title-refresh", ExpiresAt: time.Now().Add(time.Hour), Scopes: strings.Fields(openaioauth.Scopes)}
	if _, e := secrets.ModifyRecord(t.Context(), entry.CredentialKey, func(*credentials.Record) (*credentials.Record, error) { return grant.Record(), nil }); e != nil {
		t.Fatal(e)
	}
	if e := h.store.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		e := state.Catalog.Endpoints[created.EndpointID]
		e.Models = []string{"qa-model"}
		state.Catalog.Endpoints[created.EndpointID] = e
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	calls := 0
	h.models.base.Transport = modelOAuthTransportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != openaioauth.Resource+"/responses" || r.Header.Get("Authorization") != "Bearer title-access" {
			t.Error("wrong OAuth transport binding")
		}
		var wire map[string]any
		_ = json.NewDecoder(r.Body).Decode(&wire)
		if wire["stream"] != true || wire["max_output_tokens"] != nil || wire["input"].([]any)[0].(map[string]any)["role"] != "developer" {
			t.Error("title did not use plan request profile")
		}
		body := fmt.Sprintf("event: response.completed\ndata: %s\n\n", `{"type":"response.completed","response":{"id":"title","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Travel plans"}]}]}}`)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	h.models.refresh()
	title, e := h.models.generateTitle(t.Context(), agent.ModelRoute{Provider: created.EndpointID, Model: "qa-model"}, "A trip")
	if e != nil || title != "Travel plans" || calls != 1 {
		t.Fatalf("OAuth title: %q %v calls=%d", title, e, calls)
	}
}
