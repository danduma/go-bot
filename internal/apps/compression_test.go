package apps

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppJSONIsCompressedOnlyInSQLite(t *testing.T) {
	s, path := testStore(t)
	v, e := s.Create(t.Context(), "Reading", "")
	if e != nil {
		t.Fatal(e)
	}
	raw := json.RawMessage(`{"notes":[{"text":"` + strings.Repeat("读书笔记 / Reading note. ", 4000) + `"}],"free":{"a":null}}`)
	saved, e := s.WriteData(t.Context(), v.ID, Data{Value: raw})
	if e != nil || string(saved.Value) != string(raw) {
		t.Fatal("write changed JSON", e)
	}
	var packed []byte
	var kind string
	if e = s.db.QueryRow("SELECT typeof(value),value FROM data WHERE app_id=?", v.ID).Scan(&kind, &packed); e != nil || kind != "blob" || len(packed) >= len(raw) {
		t.Fatal("SQLite does not contain compressed bytes", kind, len(packed), e)
	}
	t.Logf("Synthetic reading JSON: %d bytes -> gzip %d bytes", len(raw), len(packed))
	s.Close()
	s, e = Open(path, filepath.Join(filepath.Dir(path), "projects"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	got, e := s.ReadData(t.Context(), v.ID)
	if e != nil || string(got.Value) != string(raw) {
		t.Fatal("compressed restore/reopen lost data", e)
	}
	var tables int
	if e = s.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name IN ('collections','records','releases','builds','backups')").Scan(&tables); e != nil || tables != 0 {
		t.Fatal("retired business store still created", tables, e)
	}
}
