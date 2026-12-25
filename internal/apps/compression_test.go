package apps

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppRecordsLiveOnlyInTheirOwnSQLiteFile(t *testing.T) {
	s, path := testStore(t)
	app, _ := s.Create(t.Context(), "Reading", "")
	raw := json.RawMessage(`{"notes":"` + strings.Repeat("Reading note. ", 4000) + `","free":null}`)
	if _, err := s.WriteRecords(t.Context(), app.ID, []RecordMutation{recordEdit("reading", "put", "notes", "1", string(raw))}); err != nil {
		t.Fatal(err)
	}
	var tables int
	if err := s.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name IN ('data','collections','records')").Scan(&tables); err != nil || tables != 0 {
		t.Fatal("business data in catalogue", tables, err)
	}
	db, err := sql.Open("sqlite", s.recordsPath(app.ID))
	if err != nil {
		t.Fatal(err)
	}
	var value string
	err = db.QueryRow("SELECT value FROM records WHERE collection='notes' AND id='1'").Scan(&value)
	db.Close()
	if err != nil || !strings.Contains(value, strings.Repeat("Reading note. ", 4000)) {
		t.Fatal("record truncated", err)
	}
	s.Close()
	reopened, err := Open(path, filepath.Join(filepath.Dir(path), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	record, err := reopened.GetRecord(t.Context(), app.ID, "notes", "1")
	if err != nil || string(record.Value) != value {
		t.Fatal("restart lost record", err)
	}
}
