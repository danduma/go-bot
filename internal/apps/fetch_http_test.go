package apps

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchHTTPMarketPageCannotExpandManifest(t *testing.T) {
	s, target, calls := fetchFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("page escaped manifest") })
	s.options.App = func(_ context.Context, id string) (FetchApp, error) {
		if id != "market-app" {
			t.Errorf("wrong bound app: %q", id)
		}
		return FetchApp{Market: true, Addresses: []string{target}}, nil
	}
	for _, test := range []struct {
		body   string
		status int
	}{
		{`{"url":"http://other.test/private"}`, http.StatusForbidden},
		{`{"url":"http://other.test/private","market":false}`, http.StatusBadRequest},
		{`{"url":"http://other.test/private","addresses":["http://other.test"]}`, http.StatusBadRequest},
		{`{"url":"http://other.test/private","approved":true}`, http.StatusBadRequest},
	} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/apps/market-app/fetch", strings.NewReader(test.body)))
		if w.Code != test.status {
			t.Fatalf("%s: HTTP %d %s", test.body, w.Code, w.Body.String())
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("page made %d forbidden dials", calls.Load())
	}
}

func TestFetchHTTPResponseAndRequest(t *testing.T) {
	s, target, _ := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "text/plain" {
			t.Errorf("wrong request: %s %v", r.Method, r.Header)
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte("synthetic response"))
	})
	body, _ := json.Marshal(FetchRequest{URL: target, Method: "POST", Headers: http.Header{"Content-Type": {"text/plain"}}, Body: []byte("synthetic request")})
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/apps/app/fetch", strings.NewReader(string(body))))
	var result FetchResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || result.Status != http.StatusCreated || string(result.Body) != "synthetic response" {
		t.Fatalf("HTTP %d: %+v", w.Code, result)
	}
}
