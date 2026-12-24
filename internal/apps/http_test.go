package apps

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestHTTPDataScopeAndValidation(t *testing.T) {
	s, _ := testStore(t)
	v, _ := s.Create(context.Background(), "Trip", "")
	h := s.Handler()
	cases := []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/v1/apps", "", 200}, {"GET", "/v1/apps/../../etc/passwd/data", "", 307},
		{"GET", "/v1/apps/unknown/data", "", 404},
		{"PUT", "/v1/apps/" + v.ID, `{"title":"Trip","hidden":true}`, 400},
		{"PUT", "/v1/apps/" + v.ID, `{"title":"Trip","archived":true}`, 400},
		{"PUT", "/v1/apps/" + v.ID + "/visibility", `{}`, 404},
		{"PUT", "/v1/apps/" + v.ID + "/data", `{"value":{"saved":true}}`, 200},
		{"PUT", "/v1/apps/" + v.ID + "/data", `{"value":{"saved":false},"revision":1}`, 200},
		{"PUT", "/v1/apps/" + v.ID + "/data", `{"value":[]}`, 400},
		{"PUT", "/v1/apps/" + v.ID + "/data", `{"value":{},"revision":2}`, 200},
		{"PUT", "/v1/apps/" + v.ID, `{"title":"Direct update"}`, 200},
		{"PUT", "/v1/apps/" + v.ID + "/data", `{"value":{}} {}`, 400},
		{"POST", "/v1/apps/" + v.ID + "/publish", `{}`, 404},
		{"PUT", "/v1/apps/" + v.ID + "/collections/notes", `{"fields":{"title":{"type":"string","required":true},"note":{"type":"string"}}}`, 404},
		{"PATCH", "/v1/apps/" + v.ID + "/collections/notes/records/one", `{"value":{"title":"Before","note":"Keep me"}}`, 404},
		{"PATCH", "/v1/apps/" + v.ID + "/collections/notes/records/one", `{"value":{"title":"After"}}`, 404},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.status {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
	}
	for _, path := range []string{"/v1/apps/" + v.ID, "/v1/apps/" + v.ID + "/data"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		var result map[string]any
		if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
			t.Fatal(e)
		}
		if _, ok := result["version"]; ok {
			t.Fatalf("metadata exposes a write version: %s", w.Body.String())
		}
		if strings.HasSuffix(path, "/data") {
			if revision, ok := result["revision"]; !ok || revision != float64(3) {
				t.Fatalf("data missing current write revision: %s", w.Body.String())
			}
		}

	}
}

func TestHTTPBusinessTypePersistsAndFallsBack(t *testing.T) {
	s, path := testStore(t)
	h := s.Handler()
	for _, input := range []struct{ value, want string }{{"travel", "travel"}, {"", "other"}, {"unknown-category", "other"}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/apps", strings.NewReader(`{"title":"原文 title","type":"`+input.value+`"}`)))
		var v App
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Type != input.want || v.Title != "原文 title" {
			t.Fatalf("create: %d %s", w.Code, w.Body.String())
		}
		if input.value == "travel" {
			v.Title = "A new name"
			raw, _ := json.Marshal(v)
			w = httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("PUT", "/v1/apps/"+v.ID, strings.NewReader(string(raw))))
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Type != "travel" {
				t.Fatalf("rename: %d %s", w.Code, w.Body.String())
			}
		}
	}
	s.Close()
	reopened, err := Open(path, filepath.Join(filepath.Dir(path), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	rows, err := reopened.List(t.Context())
	if err != nil || len(rows) != 3 {
		t.Fatalf("reopen: %v %v", rows, err)
	}
	var travel bool
	for _, row := range rows {
		if row.Type == "travel" && row.Title == "A new name" {
			travel = true
		}
	}
	if !travel {
		t.Fatal("business type was not preserved in SQLite")
	}
}
