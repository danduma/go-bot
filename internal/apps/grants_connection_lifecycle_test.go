package apps

import (
	"reflect"
	"testing"
)

func TestGrantsForgetRemovedConnection(t *testing.T) {
	s, _ := testStore(t)
	first, second, own := importApp(t, s, `{}`, nil), importApp(t, s, `{}`, nil), newTestApp(t, s)
	stale := Grants{AllowAsk: true, AllowJobs: true, NetworkOrigins: []string{"https://example.com"}, Connections: []string{"mail", "other"}, AllowConnectionWrites: true}
	for _, app := range []App{first, second} {
		allowGrants(t, s, app.ID, stale)
	}
	changed := 0
	s.OnGrantsChanged = func() { changed++ }
	if err := s.RemoveConnectionGrants(t.Context(), "mail"); err != nil {
		t.Fatal(err)
	}
	want := stale
	want.Connections = []string{"other"}
	for _, app := range []App{first, second} {
		got, err := s.Grants(t.Context(), app.ID)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%+v %v", got, err)
		}
	}
	if changed != 1 {
		t.Fatalf("notifications: %d", changed)
	}
	var rows int
	if err := s.db.QueryRow(`SELECT count(*) FROM app_grants WHERE app_id=?`, own.ID).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("own app: %d %v", rows, err)
	}
	// Stale clients and IDs that are no longer known remain valid input.
	if _, err := s.SaveGrants(t.Context(), first.ID, stale); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveConnectionGrants(t.Context(), "mail"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveConnectionGrants(t.Context(), "unknown"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveConnectionGrants(t.Context(), "other"); err != nil {
		t.Fatal(err)
	}
	for _, app := range []App{first, second} {
		got, err := s.Grants(t.Context(), app.ID)
		if err != nil || got.Connections == nil || len(got.Connections) != 0 {
			t.Fatalf("empty grants: %+v %v", got, err)
		}
	}
}
