package plugins

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"kami/internal/authorization"
	"kami/internal/credentials"
	"kami/plugin"
)

func TestConnectedAccountsSignInWithoutAPluginRuntime(t *testing.T) {
	store, err := credentials.Open(filepath.Join(t.TempDir(), credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	flows := authorization.New(store)
	release, err := flows.Register(authorization.Flow{Key: "connector/google", Label: "Google", Methods: []authorization.Method{{ID: "browser", Label: "Sign in"}}, Run: func(session *authorization.Session) error {
		<-session.Context.Done()
		return session.Context.Err()
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	m, err := NewManager(t.Context(), ManagerConfig{Directory: t.TempDir(), PackageMain: "/unused.mjs", Runtime: RuntimeConfig{UserID: "demo", Main: "/unused.mjs", DSHHome: t.TempDir(), Authorization: flows, Credentials: store}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, call := range []struct {
		method, body string
		status       int
	}{{http.MethodGet, "", http.StatusOK}, {http.MethodPost, `{"key":"connector/google","method":"browser"}`, http.StatusAccepted}} {
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, httptest.NewRequest(call.method, plugin.InternalPath+"/authorization", strings.NewReader(call.body)))
		if w.Code != call.status || !strings.Contains(w.Body.String(), "connector/google") {
			t.Fatalf("%s: %d %s", call.method, w.Code, w.Body)
		}
	}
}
