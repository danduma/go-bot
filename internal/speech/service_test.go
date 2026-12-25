package speech

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChoiceIsExplicitAndSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "speech.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Settings().Source != "device" {
		t.Fatal("new installations must use device recognition")
	}
	// Even an installed provider must not receive audio before selection.
	if err := s.Transcribe(context.Background(), Audio{}, func(Update) error { t.Fatal("unexpected result"); return nil }); err != ErrDevice {
		t.Fatalf("unselected: %v", err)
	}
	if err := s.Save(Settings{Source: "outside", APIKey: "test-key"}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Settings()
	if got.Source != "outside" || !got.HasAPIKey || got.APIKey != "" {
		t.Fatalf("public settings: %+v", got)
	}
	if err := reopened.Save(Settings{Source: "local", LocalURL: "http://127.0.0.1:8178/inference"}); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Save(Settings{Source: "outside"}); err != nil {
		t.Fatal(err)
	}
	if !reopened.Settings().HasAPIKey {
		t.Fatal("switching providers lost the Host key")
	}
	bytes, _ := os.ReadFile(path)
	if !strings.Contains(string(bytes), "test-key") {
		t.Fatal("key must stay on Host")
	}
}

func TestLocalCannotBeAnOutsideService(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "speech.json"))
	if err := s.Save(Settings{Source: "local", LocalURL: "https://example.com/inference"}); err == nil {
		t.Fatal("outside URL labeled local")
	}
	if s.Settings().Source != "device" {
		t.Fatal("failed save changed selection")
	}
}

func TestHTTPSettingsAndUnselectedAudio(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "speech.json"))
	h := s.Handler()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	if w := call("POST", Path+"/transcribe", "no recording"); w.Code != http.StatusConflict {
		t.Fatalf("unselected audio: %d %s", w.Code, w.Body)
	}
	w := call("PUT", Path+"/settings", `{"source":"outside","apiKey":"secret"}`)
	if w.Code != 200 || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	var got Settings
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !got.HasAPIKey {
		t.Fatalf("view: %+v %v", got, err)
	}
	if w := call("GET", Path+"/settings", ""); w.Code != 200 || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}
	if w := call("PUT", Path+"/settings", `{"source":"device"}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := call("POST", Path+"/transcribe", ""); w.Code != 409 {
		t.Fatal(w.Code)
	}
}

func TestSwitchToDeviceDoesNotRequireWorkingLocalConfiguration(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "speech.json"))
	if err := s.Save(Settings{Source: "device", LocalURL: "unfinished edit"}); err != nil {
		t.Fatalf("device fallback blocked by unused local URL: %v", err)
	}
}

// Each Host is a container, so whisper.cpp on the owner's computer is reached by Docker's name for it.
func TestLocalReachesTheComputerRunningTheHost(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "speech.json"))
	const computer = "http://host.docker.internal:8178/inference"
	if got := s.Settings().LocalURL; got != computer {
		t.Fatalf("default: %s", got)
	}
	if err := s.Save(Settings{Source: "local", LocalURL: computer}); err != nil {
		t.Fatal(err)
	}
	for _, outside := range []string{"http://host.docker.internal.example.com/inference", "http://192.0.2.1/inference", "http://example.com/inference"} {
		if err := s.Save(Settings{Source: "local", LocalURL: outside}); err == nil {
			t.Errorf("accepted %s as local", outside)
		}
	}
}
