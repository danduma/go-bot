package apps

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func recordEdit(change, op, collection, id, value string) RecordMutation {
	return RecordMutation{ChangeID: change, Operation: op, Collection: collection, ID: id, Value: json.RawMessage(value)}
}

func TestRecordsOfflineMergeDeleteAndRetry(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	app, err := s.Create(ctx, "Meals", "")
	if err != nil {
		t.Fatal(err)
	}
	write := func(m RecordMutation) RecordResult {
		t.Helper()
		r, err := s.WriteRecords(ctx, app.ID, []RecordMutation{m})
		if err != nil {
			t.Fatal(err)
		}
		return r[0]
	}
	write(recordEdit("initial", "put", "meals", "ramen", `{"name":"Ramen","kcal":640}`))
	write(recordEdit("phone", "patch", "meals", "ramen", `{"name":"Soup"}`))
	last := write(recordEdit("tablet", "patch", "meals", "ramen", `{"kcal":500}`))
	got, err := s.GetRecord(ctx, app.ID, "meals", "ramen")
	if err != nil || string(got.Value) != `{"kcal":500,"name":"Soup"}` {
		t.Fatalf("merge: %+v %v", got, err)
	}
	replay := write(recordEdit("phone", "patch", "meals", "ramen", `{"name":"Soup"}`))
	if !replay.Replayed || replay.Position != 2 {
		t.Fatalf("retry: %+v", replay)
	}
	after, _ := s.RecordChanges(ctx, app.ID, last.Position, 100)
	if len(after.Changes) != 0 || after.Position != last.Position {
		t.Fatalf("retry advanced: %+v", after)
	}
	write(recordEdit("delete", "delete", "meals", "ramen", ""))
	tombstone := write(recordEdit("late", "patch", "meals", "ramen", `{"name":"late"}`))
	if !tombstone.Record.Deleted {
		t.Fatal("edit resurrected record")
	}
	if _, err := s.GetRecord(ctx, app.ID, "meals", "ramen"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	page, err := s.RecordChanges(ctx, app.ID, 1, 2)
	if err != nil || len(page.Changes) != 2 || page.Position != 3 || !page.More {
		t.Fatalf("changes: %+v %v", page, err)
	}
}

func TestRecordsAtomicRefusalIsolationAndReopen(t *testing.T) {
	s, path := testStore(t)
	ctx := t.Context()
	a, _ := s.Create(ctx, "A", "")
	b, _ := s.Create(ctx, "B", "")
	m := recordEdit("one", "put", "items", "1", `{"title":"saved"}`)
	if _, err := s.WriteRecords(ctx, a.ID, []RecordMutation{m}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetRecord(ctx, b.ID, "items", "1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("cross-app record", err)
	}
	if _, err := s.WriteRecords(ctx, a.ID, []RecordMutation{
		recordEdit("two", "put", "items", "2", `{}`),
		recordEdit("bad", "patch", "items", "missing", `{}`),
	}); !errors.Is(err, ErrNotFound) {
		t.Fatal("refusal not returned", err)
	}
	if _, err := s.GetRecord(ctx, a.ID, "items", "2"); !errors.Is(err, ErrNotFound) {
		t.Fatal("partial batch", err)
	}
	changed := m
	changed.Value = json.RawMessage(`{"title":"different"}`)
	if _, err := s.WriteRecords(ctx, a.ID, []RecordMutation{changed}); !errors.Is(err, ErrRecordChangeConflict) {
		t.Fatal("reused ID", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path, filepath.Join(filepath.Dir(path), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.GetRecord(ctx, a.ID, "items", "1")
	if err != nil || !bytes.Contains(got.Value, []byte("saved")) {
		t.Fatalf("reopen: %+v %v", got, err)
	}
	replay, err := reopened.WriteRecords(ctx, a.ID, []RecordMutation{m})
	if err != nil || !replay[0].Replayed {
		t.Fatalf("durable retry: %+v %v", replay, err)
	}
	if _, err := os.Stat(filepath.Join(s.appRoot, a.ID, "records.sqlite")); err != nil {
		t.Fatal(err)
	}
}

func TestRecordsListQueryLimitsAndReadonly(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, _ := s.Create(ctx, "Query", "")
	mutations := make([]RecordMutation, 1002)
	for i := range mutations {
		mutations[i] = recordEdit(fmt.Sprint(i), "put", "meals", fmt.Sprint(i), fmt.Sprintf(`{"kcal":%d,"name":"meal"}`, i))
	}
	if _, err := s.WriteRecords(ctx, a.ID, mutations); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListRecords(ctx, a.ID, "meals", RecordListOptions{Where: map[string]any{"kcal": map[string]any{"gte": 1000}}, OrderBy: "-kcal", Limit: 10})
	if err != nil || len(list) != 2 || list[0].ID != "1001" {
		t.Fatalf("list: %+v %v", list, err)
	}
	result, err := s.QueryRecords(ctx, a.ID, `SELECT id, json_extract(value, '$.kcal') AS kcal FROM records WHERE collection=? AND deleted=0 ORDER BY position`, "meals")
	if err != nil || len(result.Rows) != 1000 || !result.Truncated {
		t.Fatalf("query: %d %v %v", len(result.Rows), result.Truncated, err)
	}
	for _, query := range []string{
		`DELETE FROM records`, `SELECT 1; SELECT 2`, `ATTACH DATABASE '/tmp/other.sqlite' AS other`,
		`PRAGMA query_only=OFF`, `WITH x AS (SELECT 1) DELETE FROM records`,
	} {
		if _, err := s.QueryRecords(ctx, a.ID, query); err == nil {
			t.Fatalf("accepted %q", query)
		}
	}
	for _, query := range []string{`SELECT ';' /* ; */; -- tail`, `WITH x AS (SELECT 1) SELECT * FROM x`, `SELECT 'it''s;ok'`} {
		if _, err := s.QueryRecords(ctx, a.ID, query); err != nil {
			t.Fatalf("valid %q: %v", query, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.QueryRecords(cancelled, a.ID, `SELECT 1`); err == nil {
		t.Fatal("ignored cancellation")
	}
	if _, err := s.QueryRecords(ctx, a.ID, `WITH RECURSIVE x(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM x) SELECT sum(n) FROM x`); err == nil {
		t.Fatal("unbounded query")
	}
}

func TestRecordsBoundariesAndDeleteApproval(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, _ := s.Create(ctx, "Limits", "")
	value := `{"text":"` + strings.Repeat("x", MaxRecordBytes-len(`{"text":""}`)) + `"}`
	if _, err := s.WriteRecords(ctx, a.ID, []RecordMutation{recordEdit("limit", "put", "notes", "1", value)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteRecords(ctx, a.ID, []RecordMutation{recordEdit("large", "patch", "notes", "1", `{"extra":"x"}`)}); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatal(err)
	}
	many := make([]RecordMutation, 21)
	for i := range many {
		many[i] = recordEdit(fmt.Sprint(i), "delete", "notes", fmt.Sprint(i), "")
	}
	if RecordBatchNeedsApproval(many[:20]) || !RecordBatchNeedsApproval(many) {
		t.Fatal("delete threshold")
	}
	for i := range many {
		many[i].ID = "same"
	}
	if RecordBatchNeedsApproval(many) {
		t.Fatal("counted retries as distinct deletes")
	}
}

func TestRecordsZIPSnapshot(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, _ := s.Create(ctx, "Snapshot", "")
	if _, err := s.WriteRecords(ctx, a.ID, []RecordMutation{recordEdit("one", "put", "items", "1", `{"keep":true}`)}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.projectsRoot, a.ID, "index.html"), []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	upload := filepath.Join(s.assetRoot, a.ID, "photo")
	if err := os.MkdirAll(upload, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(upload, "original"), []byte("photo"), 0600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := s.ExportRecords(ctx, a.ID, &buf); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range z.File {
		seen[f.Name] = true
		if f.Name != "records.sqlite" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "snapshot.sqlite")
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var value string
		if err := db.QueryRow(`SELECT value FROM records WHERE collection='items' AND id='1'`).Scan(&value); err != nil || value != `{"keep":true}` {
			t.Fatal(value, err)
		}
	}
	for _, name := range []string{"records.sqlite", "source/index.html", "uploads/photo/original", "uploads.json"} {
		if !seen[name] {
			t.Fatal("missing ZIP entry", name)
		}
	}
}

func TestRecordsGeneratedIDsCollectionsAndWatch(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, _ := s.Create(ctx, "Watch", "")
	var announced []Change
	s.OnChange(func(change Change) { announced = append(announced, change) })
	m := recordEdit("generated", "put", "meals", "", `{"name":"one"}`)
	saved, err := s.WriteRecords(ctx, a.ID, []RecordMutation{m})
	if err != nil || len(saved) != 1 || !validID(saved[0].Record.ID) {
		t.Fatalf("generated: %+v %v", saved, err)
	}
	replay, err := s.WriteRecords(ctx, a.ID, []RecordMutation{m})
	if err != nil || !replay[0].Replayed || replay[0].Record.ID != saved[0].Record.ID {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	if len(announced) != 1 || announced[0].App != a.ID || announced[0].Position == nil || *announced[0].Position != 1 {
		t.Fatalf("watch: %+v", announced)
	}
	names, err := s.RecordCollections(ctx, a.ID)
	if err != nil || len(names) != 1 || names[0] != "meals" {
		t.Fatalf("collections: %+v %v", names, err)
	}
	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.recordsPath(a.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("records not removed", err)
	}
	if _, err := s.WriteRecords(ctx, a.ID, []RecordMutation{m}); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted app recreated", err)
	}
}

func TestRecordsListUsesLiteralFieldNames(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, _ := s.Create(ctx, "Fields", "")
	if _, err := s.WriteRecords(ctx, a.ID, []RecordMutation{recordEdit("fields", "put", "items", "one", `{"a\"b":3,"a.b":4,"":5}`)}); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]any{`a"b`: 3, "a.b": 4, "": 5} {
		list, err := s.ListRecords(ctx, a.ID, "items", RecordListOptions{Where: map[string]any{key: value}})
		if err != nil || len(list) != 1 {
			t.Fatalf("literal field %q: %+v %v", key, list, err)
		}
	}
}

func TestAppListKeepsOtherAppsWhenOneRecordsFileIsBroken(t *testing.T) {
	s, _ := testStore(t)
	broken, _ := s.Create(t.Context(), "Broken records", "")
	_, _ = s.Create(t.Context(), "Working app", "")
	if err := os.MkdirAll(filepath.Dir(s.recordsPath(broken.ID)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.recordsPath(broken.ID), []byte("broken database"), 0600); err != nil {
		t.Fatal(err)
	}
	list, err := s.List(t.Context())
	if err != nil || len(list) != 2 {
		t.Fatal("one records file hid other apps", len(list), err)
	}
}
