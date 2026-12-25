package host

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSpeechSettingsFailureDoesNotStopHost(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "speech.json"), []byte("broken settings"), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := speechHandler(root)
	if err != nil {
		t.Fatalf("optional speech settings stop Host startup: %v", err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/speech/settings", nil))
	if w.Code != 503 {
		t.Fatalf("unavailable speech must be visible: %d %s", w.Code, w.Body)
	}
}
