package controller

import (
	"kami/internal/speech"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpeechRoutesUseAuthenticatedHost(t *testing.T) {
	service, err := speech.Open(filepath.Join(t.TempDir(), "speech.json"))
	if err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, "docker", &fakeDriver{}, func(w http.ResponseWriter, r *http.Request) {
		if controlReply(w, r) {
			return
		}
		service.Handler().ServeHTTP(w, r)
	})
	if err := manager.CreateAccount(t.Context(), "speaker"); err != nil {
		t.Fatal(err)
	}
	if err := manager.Ensure(t.Context(), "speaker"); err != nil {
		t.Fatal(err)
	}
	out := controllerCall(manager, "GET", speech.Path+"/settings", "speaker", "")
	if out.Code != 200 || !strings.Contains(out.Body.String(), `"source":"device"`) {
		t.Fatalf("%d %s", out.Code, out.Body)
	}
	out = controllerCall(manager, "GET", speech.Path+"/settings", "missing", "")
	if out.Code != 401 {
		t.Fatal(out.Code)
	}
}
