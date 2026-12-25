package connectors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"kami/internal/authorization"
	"kami/internal/credentials"
	"kami/internal/mcpclient"
	mcpconfig "kami/mcp"
)

// Exercise the real authorization surface and connector OAuth prompt. No
// provider request or browser is needed to obtain the initial authorization URL.
func TestChatPOSTHandsOffOneExistingOAuthAttempt(t *testing.T) {
	f := newFixture(t)
	surface := authorization.NewSurface(t.Context(), f.authorization, nil)
	t.Cleanup(surface.Close)
	f.options.Chat = &ChatOptions{
		Resolve: func(context.Context, string, string) (ChatRequest, error) {
			return ChatRequest{Service: "google", Continuation: "Find the synthetic meeting"}, nil
		},
		Authorization: func(ctx context.Context, method string, input any) (json.RawMessage, error) {
			raw, err := json.Marshal(input)
			if err != nil {
				return nil, err
			}
			value, err := surface.Handle(ctx, method, raw)
			if err != nil {
				return nil, err
			}
			return json.Marshal(value)
		},
	}
	c, err := f.Add(t.Context(), Input{Service: "google", Values: map[string]string{"clientId": "synthetic-app", "clientSecret": "synthetic-secret"}})
	if err != nil {
		t.Fatal(err)
	}
	// Merely rendering a card must not start authorization.
	w := httptest.NewRecorder()
	f.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, Path+"/chat/owner/card", nil))
	if f.authorization.Describe(record(c.ID)).InFlight {
		t.Fatal("GET started authorization")
	}
	var first string
	for range 2 {
		w := httptest.NewRecorder()
		f.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, Path+"/chat/owner/card", strings.NewReader(`{}`)))
		var flow ChatFlow
		if err := json.Unmarshal(w.Body.Bytes(), &flow); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || flow.URL == "" || flow.ConnectionID != c.ID {
			t.Fatalf("handoff: %d %+v", w.Code, flow)
		}
		u, err := url.Parse(flow.URL)
		if err != nil || u.Query().Get("state") == "" || u.Query().Get("client_id") != "synthetic-app" {
			t.Fatalf("authorization URL: %q %v", flow.URL, err)
		}
		if first != "" && first != flow.URL {
			t.Fatal("repeated Connect started another browser attempt")
		}
		first = flow.URL
	}
	entries, err := surface.Handle(t.Context(), "list", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	rows := entries.([]authorization.EntryView)
	if len(rows) != 1 || !rows[0].InFlight || rows[0].AttemptID == "" {
		t.Fatalf("attempt must remain available to Settings: %+v", rows)
	}
	got, _ := f.store.connection(c.ID)
	if got.Access != ReadOnly || got.Shell {
		t.Fatalf("handoff changed permissions: %+v", got)
	}
}

func TestChatVerifiedOwnerAccessDoesNotStartAuthorization(t *testing.T) {
	f := newFixture(t)
	f.options.Chat = &ChatOptions{
		Resolve: func(context.Context, string, string) (ChatRequest, error) {
			return ChatRequest{Service: "google", Continuation: "Find the synthetic meeting"}, nil
		},
		Resume: func(context.Context, string, string, string) error { return nil },
		Authorization: func(context.Context, string, any) (json.RawMessage, error) {
			t.Fatal("verified owner access started authorization")
			return nil, nil
		},
	}
	c := Connection{ID: "google", Service: "google", Method: App, Name: "Google", Access: Write, Shell: true, Index: []string{}}
	if err := f.store.add(c); err != nil {
		t.Fatal(err)
	}
	if _, err := f.credentials.ModifyRecord(t.Context(), record(c.ID), func(*credentials.Record) (*credentials.Record, error) { return encodeGrantTest(), nil }); err != nil {
		t.Fatal(err)
	}
	flow, err := f.StartChat(t.Context(), "owner", "card")
	if err != nil || flow.Status != "completed" || flow.URL != "" {
		t.Fatalf("verified flow: %+v %v", flow, err)
	}
	got, _ := f.store.connection(c.ID)
	if got.Access != Write || !got.Shell {
		t.Fatalf("owner choices changed: %+v", got)
	}
}

func TestChatPOSTHandsOffExistingMCPAuthority(t *testing.T) {
	f := newFixture(t)
	var provider *httptest.Server
	provider = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource":
			_ = json.NewEncoder(w).Encode(map[string]any{"resource": provider.URL + "/mcp", "authorization_servers": []string{provider.URL}})
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": provider.URL, "authorization_endpoint": provider.URL + "/authorize", "token_endpoint": provider.URL + "/token", "response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"}})
		case "/mcp":
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+provider.URL+`/.well-known/oauth-protected-resource"`)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Errorf("initial handoff attempted an unexpected provider request: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(provider.Close)
	manager := mcpclient.NewManager(t.Context(), mcpclient.ManagerOptions{Authorization: f.authorization, Credentials: f.credentials})
	t.Cleanup(func() { _ = manager.Close() })
	f.options.MCP = manager
	f.options.Chat = &ChatOptions{Resolve: func(context.Context, string, string) (ChatRequest, error) {
		return ChatRequest{Service: "notion", Continuation: "Find the synthetic page"}, nil
	}}
	c := Connection{ID: "notion", Service: "notion", Method: SignIn, Name: "Notion", URL: provider.URL + "/mcp", Access: ReadOnly, Index: []string{}}
	if err := f.store.add(c); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(t.Context(), c.ID, owner, mcpconfig.Server{Transport: "streamable-http", URL: c.URL, OAuth: &mcpconfig.OAuth{ClientID: "synthetic-client"}}); err != nil {
		t.Fatal(err)
	}
	handler := manager.ControllerOAuth(f.Handler())
	var first string
	for range 2 {
		request := httptest.NewRequest(http.MethodPost, Path+"/chat/owner/card", strings.NewReader(`{}`))
		request.Header.Set(mcpconfig.OAuthCallbackHeader, "http://127.0.0.1:9090"+mcpconfig.OAuthCallbackPath+"synthetic-owner")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		var flow ChatFlow
		if err := json.Unmarshal(response.Body.Bytes(), &flow); err != nil {
			t.Fatal(err)
		}
		if response.Code != 200 || flow.Status != "signin" || !strings.HasPrefix(flow.URL, provider.URL+"/authorize?") {
			t.Fatalf("MCP handoff: %d %+v", response.Code, flow)
		}
		if first != "" && first != flow.URL {
			t.Fatal("MCP Connect started a duplicate browser attempt")
		}
		first = flow.URL
	}
}
