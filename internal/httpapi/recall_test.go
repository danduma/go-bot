package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
)

func TestRecallRouteReadsSavedRecordsAndRespectsVisibility(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	host := &hostruntime.NativeHost{ReadSession: func(context.Context, string) (sessionformat.PhysicalArtifact, error) {
		return sessionformat.PhysicalArtifact{Events: []sessionformat.Event{{Seq: 6, Type: "turn/start", Data: json.RawMessage(`{"turn":3}`)}, {Seq: 7, Type: "user/message", Data: json.RawMessage(`{"source":{"kind":"memory-recall","owner":"owner-message","result":{"policy":"grep","notes":[{"path":"people/anna.md","mode":"mention"}]}}}`)}}}, nil
	}}
	for i := 0; i < 2; i++ { // A new handler after restart reads the same durable record.
		h := NewNativeHostHTTP(host, NativeWorkerHTTPOptions{})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/sessions/"+id+"/recall", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), "people/anna.md") || !strings.Contains(w.Body.String(), "owner-message") {
			t.Fatalf("recall: %d %s", w.Code, w.Body.String())
		}
	}
	for turn, want := range map[string]bool{"3": true, "4": false} {
		w := httptest.NewRecorder()
		NewNativeHostHTTP(host, NativeWorkerHTTPOptions{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/sessions/"+id+"/recall?turn="+turn, nil))
		if w.Code != 200 || strings.Contains(w.Body.String(), "people/anna.md") != want {
			t.Fatalf("recall of turn %s: %d %s", turn, w.Code, w.Body.String())
		}
	}
	hidden := NewNativeHostHTTP(host, NativeWorkerHTTPOptions{SessionVisible: func(string) bool { return false }})
	w := httptest.NewRecorder()
	hidden.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/sessions/"+id+"/recall", nil))
	if w.Code != 404 {
		t.Fatalf("hidden recall: %d", w.Code)
	}
}
