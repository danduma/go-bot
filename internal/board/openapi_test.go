package board

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"go-bot/harness/memory"
	"gopkg.in/yaml.v3"
)

func TestEveryDocumentedRouteExists(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	store, _ := open(t)
	handler := Handler{Store: store, Memory: memory.NewStore(t.TempDir()), Refresh: func() error { return nil }}
	count := 0
	for path, operations := range document.Paths {
		if !strings.HasPrefix(path, Path) {
			continue
		}
		for method := range operations {
			if method == "parameters" {
				continue
			}
			count++
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(strings.ToUpper(method), strings.ReplaceAll(path, "{id}", "missing"), strings.NewReader("{}")))
			// An unknown route answers in plain text, a missing row in JSON.
			if recorder.Code == http.StatusNotFound && recorder.Header().Get("Content-Type") != "application/json" {
				t.Errorf("%s %s is documented but not served", method, path)
			}
		}
	}
	if count != 13 {
		t.Errorf("the reference documents %d Board operations; the handler serves 13", count)
	}
}
