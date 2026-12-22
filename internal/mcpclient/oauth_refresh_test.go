package mcpclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func refreshFixture(t *testing.T, handler http.HandlerFunc) (*oauthGrantStore, oauthGrant, *http.Client) {
	t.Helper()
	remote := httptest.NewServer(handler)
	t.Cleanup(remote.Close)
	store, err := newOAuthGrantStore(filepath.Join(t.TempDir(), "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.credentials.Close() })
	grant := fixtureOAuthGrant()
	grant.Token.Expiry = time.Now().Add(-time.Hour)
	grant.Config.Endpoint.TokenURL = remote.URL
	grant.Config.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	saveFixtureOAuthClient(t, store, &grant)
	if err := store.put(t.Context(), "mail", grant); err != nil {
		t.Fatal(err)
	}
	return store, grant, remote.Client()
}

func answerRotation(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "rotated-access", "refresh_token": "rotated-refresh", "token_type": "Bearer", "expires_in": 3600})
}

func TestOAuthRefreshRecoversFromTemporaryFailures(t *testing.T) {
	for name, failure := range map[string]func(http.ResponseWriter){
		"server error":    func(w http.ResponseWriter) { http.Error(w, "down", http.StatusBadGateway) },
		"rate limit":      func(w http.ResponseWriter) { http.Error(w, `{"error":"slow_down"}`, http.StatusTooManyRequests) },
		"broken response": func(http.ResponseWriter) { panic(http.ErrAbortHandler) },
		"temporary refuse": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"temporarily_unavailable"}`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			var down atomic.Bool
			down.Store(true)
			store, grant, client := refreshFixture(t, func(w http.ResponseWriter, _ *http.Request) {
				if down.Load() {
					failure(w)
					return
				}
				answerRotation(w)
			})
			var required atomic.Int32
			handler := &observedOAuthHandler{base: &storedOAuthHandler{source: store.tokenSource(t.Context(), "mail", grant, client)}, required: func(error) { required.Add(1) }, issued: func(*oauth2.Token) {}}
			authorize := func() error {
				request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://127.0.0.1/mcp", nil)
				request.Header.Set("Authorization", "Bearer "+grant.Token.AccessToken)
				return handler.Authorize(t.Context(), request, &http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody})
			}
			if err := authorize(); err == nil || authorizationRequired(err) || required.Load() != 0 {
				t.Fatalf("temporary failure asked for authorization: %v", err)
			}
			down.Store(false)
			if err := authorize(); err != nil {
				t.Fatal("connection did not recover", err)
			}
			source, _ := handler.TokenSource(t.Context())
			if token, err := source.Token(); err != nil || token.AccessToken != "rotated-access" {
				t.Fatal(token, err)
			}
		})
	}
}

func TestOAuthRefreshStopsAfterARealRejection(t *testing.T) {
	var requests atomic.Int32
	store, grant, client := refreshFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	})
	source := store.tokenSource(t.Context(), "mail", grant, client)
	for range 2 {
		if _, err := source.Token(); !authorizationRequired(err) {
			t.Fatal(err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("rejected token was sent %d times", requests.Load())
	}
}

func TestOAuthCancelledRequestLeavesTheRefreshRunning(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	store, grant, client := refreshFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			close(started)
		}
		<-release
		answerRotation(w)
	})
	source := store.tokenSource(t.Context(), "mail", grant, client).(*persistentOAuthTokenSource)
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { result <- source.refreshRejected(ctx, grant.Token.AccessToken) }()
	<-started
	cancel()
	select {
	case err := <-result:
		if err == nil || authorizationRequired(err) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled request kept waiting")
	}
	close(release)
	if token, err := source.Token(); err != nil || token.AccessToken != "rotated-access" || requests.Load() != 1 {
		t.Fatal(token, err, requests.Load())
	}
}

func TestOAuthConnectionShutdownEndsTheRefresh(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	store, grant, client := refreshFixture(t, func(http.ResponseWriter, *http.Request) { close(started); <-release })
	defer close(release)
	ctx, cancel := context.WithCancel(t.Context())
	source := store.tokenSource(ctx, "mail", grant, client)
	result := make(chan error, 1)
	go func() { _, err := source.Token(); result <- err }()
	<-started
	cancel()
	select {
	case err := <-result:
		if err == nil || authorizationRequired(err) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not end the refresh")
	}
}
