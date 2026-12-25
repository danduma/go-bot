package modelauth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"kami/internal/authorization"
	"kami/internal/credentials"
	"kami/thirdparty/openaioauth"
)

type fixture struct {
	initialExchangeFailure            atomic.Bool
	manager                           *Manager
	surface                           *authorization.Surface
	store                             *credentials.Store
	nonce, challenge, subject, scopes string
	refreshes, exchanges              atomic.Int32
	terminal                          atomic.Bool
}

func setup(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{subject: "account-one", scopes: openaioauth.Scopes}
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "fixture", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(private.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(private.E)).Bytes())}}})
		case "/token":
			_ = r.ParseForm()
			if r.Form.Get("client_id") != "oaiapp_fixture" || r.Form.Get("resource") != openaioauth.Resource {
				t.Error("wrong client or resource")
			}
			if r.Form.Get("grant_type") == "refresh_token" {
				f.refreshes.Add(1)
				if r.Form.Get("scope") != "" {
					t.Error("refresh must retain original scopes")
				}
				if f.terminal.Load() {
					w.WriteHeader(400)
					_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "rotated-access", "refresh_token": "rotated-refresh", "token_type": "Bearer", "expires_in": 3600})
				return
			}
			if f.exchanges.Add(1) == 1 && f.initialExchangeFailure.Load() {
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			digest := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(digest[:]) != f.challenge || r.Form.Get("redirect_uri") != openaioauth.RedirectURI || r.Form.Get("code") != "synthetic-code" {
				t.Error("PKCE or callback exchange mismatch")
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": server.URL, "aud": "oaiapp_fixture", "sub": f.subject, "email": "user@example.test", "nonce": f.nonce, "exp": time.Now().Add(time.Hour).Unix()})
			token.Header["kid"] = "fixture"
			signed, _ := token.SignedString(private)
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "initial-access", "refresh_token": "initial-refresh", "id_token": signed, "token_type": "Bearer", "expires_in": 3600, "scope": f.scopes})
		case "/models":
			if r.Header.Get("Authorization") == "" {
				t.Error("model list missing token")
			}
			_, _ = w.Write([]byte(`{"models":[{"slug":"visible","display_name":"Visible model","visibility":"list"},{"slug":"hidden","visibility":"hide"}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	f.store, err = credentials.Open(filepath.Join(t.TempDir(), credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.store.Close() })
	service := authorization.New(f.store)
	remote := openaioauth.New()
	remote.Issuer = server.URL
	remote.TokenURL = server.URL + "/token"
	remote.JWKSURL = server.URL + "/keys"
	remote.ModelsURL = server.URL + "/models"
	f.manager = New(f.store, service, remote)
	t.Cleanup(f.manager.Close)
	if err := f.manager.EnsureFlow("model/oauth-fixture", "urn:uuid:fixture"); err != nil {
		t.Fatal(err)
	}
	f.surface = authorization.NewScopedSurface(t.Context(), service, nil, func(k string) bool { return strings.HasPrefix(k, "model/") })
	t.Cleanup(f.surface.Close)
	return f
}
func (f *fixture) handle(t *testing.T, method string, input any) authorization.View {
	t.Helper()
	raw, _ := json.Marshal(input)
	value, e := f.surface.Handle(t.Context(), method, raw)
	if e != nil {
		t.Fatal(e)
	}
	return value.(authorization.View)
}
func (f *fixture) begin(t *testing.T) authorization.View {
	t.Helper()
	view := f.handle(t, "start", map[string]string{"key": "model/oauth-fixture", "method": "chatgpt"})
	deadline := time.Now().Add(3 * time.Second)
	for len(view.Prompts) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("missing prompt")
		}
		time.Sleep(time.Millisecond)
		view = f.handle(t, "get", map[string]string{"id": view.ID})
	}
	login, e := url.Parse(view.Prompts[0].Loopback.AuthorizationURL)
	if e != nil {
		t.Fatal(e)
	}
	f.nonce, f.challenge = login.Query().Get("nonce"), login.Query().Get("code_challenge")
	return view
}
func (f *fixture) finish(t *testing.T, view authorization.View, raw string) authorization.View {
	t.Helper()
	view = f.handle(t, "answer", map[string]any{"id": view.ID, "promptId": view.Prompts[0].ID, "answer": raw})
	deadline := time.Now().Add(3 * time.Second)
	for view.Status == "running" {
		if time.Now().After(deadline) {
			t.Fatal("authorization did not settle")
		}
		time.Sleep(time.Millisecond)
		view = f.handle(t, "get", map[string]string{"id": view.ID})
	}
	return view
}
func callback(view authorization.View) string {
	return openaioauth.RedirectURI + "?" + url.Values{"code": {"synthetic-code"}, "state": {view.Prompts[0].Loopback.State}, "client_id": {"oaiapp_fixture"}}.Encode()
}
func (f *fixture) connected(t *testing.T) {
	t.Helper()
	v := f.begin(t)
	v = f.finish(t, v, callback(v))
	if v.Status != "authorized" {
		t.Fatalf("authorization: %s", v.Error)
	}
}
func TestAuthorizationIdentityRefreshAndDisconnect(t *testing.T) {
	f := setup(t)
	f.connected(t)
	g, e := f.manager.Grant("model/oauth-fixture")
	if e != nil || g.Status() != "connected" || g.ClientID != "oaiapp_fixture" || g.Subject != "account-one" {
		t.Fatalf("grant mismatch: %v", e)
	}
	models, e := f.manager.Models(t.Context(), "model/oauth-fixture")
	if e != nil || len(models) != 1 || models[0].Slug != "visible" {
		t.Fatalf("account model catalog: %v", e)
	}
	_, e = f.store.ModifyRecord(t.Context(), "model/oauth-fixture", func(*credentials.Record) (*credentials.Record, error) {
		g.ExpiresAt = time.Now().Add(-time.Minute)
		return g.Record(), nil
	})
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			token, e := f.manager.Token(t.Context(), "model/oauth-fixture")
			if e != nil || token != "rotated-access" {
				t.Errorf("refresh result: %v", e)
			}
		}()
	}
	wg.Wait()
	if f.refreshes.Load() != 1 {
		t.Fatalf("rotating token reused %d times", f.refreshes.Load())
	}
	if e := f.manager.Disconnect(t.Context(), "model/oauth-fixture"); e != nil {
		t.Fatal(e)
	}
	g, _ = f.manager.Grant("model/oauth-fixture")
	if g.AccessToken != "" || g.RefreshToken != "" || g.IDToken != "" || g.Status() != "reauthorization_required" || g.ClientID != "oaiapp_fixture" || !g.SignedOut {
		t.Fatal("disconnect did not retain only registration")
	}
	v := f.begin(t)
	u, _ := url.Parse(v.Prompts[0].Loopback.AuthorizationURL)
	if u.Query().Get("client_id") != "oaiapp_fixture" || u.Query().Get("id_token_hint") != "" || u.Query().Get("agent_name_hint") != "" {
		t.Fatal("reauthorization binding or sensitive login URL")
	}
	if v = f.finish(t, v, callback(v)); v.Status != "authorized" {
		t.Fatal(v.Error)
	}
}
func TestWrongStateOrIdentityDoesNotReplaceGrant(t *testing.T) {
	f := setup(t)
	f.connected(t)
	before, _ := f.store.ReadRecord("model/oauth-fixture")
	v := f.begin(t)
	f.subject = "another-account"
	v = f.finish(t, v, callback(v))
	if v.Status != "failed" {
		t.Fatal("wrong identity accepted")
	}
	after, _ := f.store.ReadRecord("model/oauth-fixture")
	if string(before.Payload) != string(after.Payload) {
		t.Fatal("failed sign-in overwrote saved grant")
	}
	v = f.begin(t)
	bad := strings.Replace(callback(v), v.Prompts[0].Loopback.State, "wrong", 1)
	count := f.exchanges.Load()
	v = f.finish(t, v, bad)
	if v.Status != "failed" || f.exchanges.Load() != count {
		t.Fatal("wrong state reached token exchange")
	}
}
func TestMissingPlanScopeAndTerminalRenewal(t *testing.T) {
	f := setup(t)
	f.scopes = "openid email"
	f.connected(t)
	g, _ := f.manager.Grant("model/oauth-fixture")
	if g.Status() != "permission_required" {
		t.Fatal("identity was treated as inference permission")
	}
	if _, e := f.manager.Token(t.Context(), "model/oauth-fixture"); e == nil {
		t.Fatal("missing plan scope could invoke model")
	}
	f.scopes = openaioauth.Scopes
	f.connected(t)
	g, _ = f.manager.Grant("model/oauth-fixture")
	g.ExpiresAt = time.Now().Add(-time.Minute)
	_, _ = f.store.ModifyRecord(t.Context(), "model/oauth-fixture", func(*credentials.Record) (*credentials.Record, error) { return g.Record(), nil })
	f.terminal.Store(true)
	if _, e := f.manager.Token(t.Context(), "model/oauth-fixture"); e == nil {
		t.Fatal("invalid refresh token accepted")
	}
	g, _ = f.manager.Grant("model/oauth-fixture")
	if g.RefreshToken != "" || g.ClientID != "oaiapp_fixture" || g.SignedOut {
		t.Fatal("terminal renewal did not clear unusable tokens")
	}
}
func TestScopedSurfaceRejectsOtherKeys(t *testing.T) {
	f := setup(t)
	blocked := authorization.NewScopedSurface(t.Context(), f.manager.service, nil, func(k string) bool { return !strings.HasPrefix(k, "model/") })
	defer blocked.Close()
	value, e := blocked.Handle(t.Context(), "list", json.RawMessage(`{}`))
	if e != nil || len(value.([]authorization.EntryView)) != 0 {
		t.Fatal("model flow leaked to plugin surface")
	}
	for _, method := range []string{"start", "disconnect", "cancelKey"} {
		if _, e := blocked.Handle(context.Background(), method, json.RawMessage(`{"key":"model/oauth-fixture"}`)); e == nil {
			t.Fatalf("%s bypassed scope", method)
		}
	}
}
func TestCallbackRejectsDuplicatesAndChangedRegistration(t *testing.T) {
	for _, raw := range []string{openaioauth.RedirectURI + "?state=s&state=s&code=c&client_id=x", openaioauth.RedirectURI + "?state=s&code=c&code=d&client_id=x", openaioauth.RedirectURI + "?state=s&code=c&client_id=other", "http://localhost:8083/auth/callback?state=s&code=c&client_id=expected"} {
		if _, _, e := validateCallback(raw, "s", "expected"); e == nil {
			t.Fatal("accepted invalid callback")
		}
	}
}

func TestExpiredInitialCodeRetainsIssuedClientForRetry(t *testing.T) {
	f := setup(t)
	f.initialExchangeFailure.Store(true)
	view := f.begin(t)
	view = f.finish(t, view, callback(view))
	if view.Status != "failed" {
		t.Fatal("expired code was accepted")
	}
	if g, _ := f.manager.Grant("model/oauth-fixture"); g.ClientID != "" {
		t.Fatal("unverified identity was persisted")
	}
	view = f.begin(t)
	login, _ := url.Parse(view.Prompts[0].Loopback.AuthorizationURL)
	if login.Query().Get("client_id") != "oaiapp_fixture" || login.Query().Get("agent_name_hint") != "" {
		t.Fatal("retry created another registration")
	}
	view = f.finish(t, view, callback(view))
	if view.Status != "authorized" {
		t.Fatal(view.Error)
	}
}
