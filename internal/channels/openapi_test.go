package channels

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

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
	handler, count := newFixture(t).service.Handler(), 0
	for path, operations := range document.Paths {
		if path != Path && !strings.HasPrefix(path, Path+"/") {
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
			if recorder.Code == http.StatusMethodNotAllowed || recorder.Code == http.StatusNotFound && recorder.Header().Get("Content-Type") != "application/json" {
				t.Errorf("%s %s is documented but not served", method, path)
			}
		}
	}
	if count != 7 {
		t.Errorf("the reference documents %d operations; the handler serves 7", count)
	}
}
