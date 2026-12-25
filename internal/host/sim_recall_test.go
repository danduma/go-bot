//go:build sim

package host

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSimPolicyRoutePersistsAcrossRestart(t *testing.T) {
	data := t.TempDir()
	s := &simulation{where: place{data: data}}
	if s.routes()["policy"] == nil {
		t.Fatal("policy route missing")
	}
	w := httptest.NewRecorder()
	s.policyHTTP(w, httptest.NewRequest(http.MethodPost, SimPath+"policy", strings.NewReader(`{"policy":"grep"}`)))
	if w.Code != 200 || s.recallPolicy() != "grep" {
		t.Fatalf("set policy: %d %s", w.Code, w.Body.String())
	}
	restarted := &simulation{where: place{data: data}}
	if err := restarted.loadRecallPolicy(); err != nil {
		t.Fatal(err)
	}
	if restarted.recallPolicy() != "grep" {
		t.Fatal("restart lost policy")
	}
}
