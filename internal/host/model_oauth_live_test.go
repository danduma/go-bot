package host

// Opt-in local QA listener. It exercises production model settings/authorization
// handlers and never starts an Agent or sends an inference request.
import (
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"kami/internal/credentials"
	"kami/thirdparty/openaioauth"
)

func TestModelOAuthLive(t *testing.T) {
	address := os.Getenv("KAMI_MODEL_OAUTH_LIVE")
	if address == "" {
		t.Skip("manual OpenAI sign-in requires KAMI_MODEL_OAUTH_LIVE")
	}
	var remote *openaioauth.Client
	if os.Getenv("KAMI_MODEL_OAUTH_FIXTURE") == "1" {
		remote = fakeModelOAuthProvider(t)
	}
	h, secrets := newModelOAuthFixture(t, remote)
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/__test/refresh" && r.Method == http.MethodPost {
			for _, e := range h.store.Snapshot().Models.Endpoints {
				if e.AuthType != "oauth" {
					continue
				}
				g, err := h.oauth.Grant(e.CredentialKey)
				if err != nil || g.Status() != "connected" {
					continue
				}
				// Force the production request-time renewal path without waiting an hour.
				_, err = secrets.ModifyRecord(r.Context(), e.CredentialKey, func(*credentials.Record) (*credentials.Record, error) {
					g.ExpiresAt = time.Now().Add(-time.Minute)
					return g.Record(), nil
				})
				if err == nil {
					_, err = h.oauth.Token(r.Context(), e.CredentialKey)
				}
				if err != nil {
					settingsError(w, 422, err.Error())
				} else {
					settingsJSON(w, 200, map[string]bool{"refreshed": true})
				}
				return
			}
			settingsError(w, 409, "No connected ChatGPT account.")
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/v1/settings/models") {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	t.Log("Model OAuth QA ready; no inference route is exposed.")
	select {
	case <-t.Context().Done():
	case <-time.After(20 * time.Minute):
	}
}
