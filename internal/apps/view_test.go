package apps

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestClientViewContainsRenderedUIAndJSONWithoutSource(t *testing.T) {
	s, _ := testStore(t)
	v, e := s.Create(t.Context(), "My trip", "travel")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.WriteData(t.Context(), v.ID, Data{Value: json.RawMessage(`{"note":"Passport"}`)}); e != nil {
		t.Fatal(e)
	}
	if _, e = publishTestHTML(t, s, t.Context(), v.ID, "<h1>My trip</h1>"); e != nil {
		t.Fatal(e)
	}
	get := func() View {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/v1/apps/"+v.ID+"/view", nil))
		if w.Code != 200 || bytes.Contains(w.Body.Bytes(), []byte(`"source":`)) {
			t.Fatalf("unexpected client view: %d %s", w.Code, w.Body)
		}
		var view View
		if e := json.Unmarshal(w.Body.Bytes(), &view); e != nil {
			t.Fatal(e)
		}
		return view
	}
	view := get()
	if view.App.Title != "My trip" || view.HTML == "" || string(view.Data.Value) != `{"note":"Passport"}` {
		t.Fatal("client payload incomplete")
	}
}
