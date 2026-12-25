package apps

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func testStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "apps.sqlite")
	s, e := Open(path, filepath.Join(filepath.Dir(path), "projects"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

const source = `import React from 'react'; import {app} from '@kami/apps'; export default function App(){return <button onClick={()=>app.db.collection("notes").list()}>Hello</button>}`

func TestPublishDataAndRecovery(t *testing.T) {
	ctx := context.Background()
	s, path := testStore(t)
	v, e := s.Create(ctx, "Trip", "")
	if e != nil {
		t.Fatal(e)
	}
	d, e := writeTestRecord(s, ctx, v.ID, recordSnapshot{Value: json.RawMessage(`{"notes":"keep me"}`)})
	if e != nil {
		t.Fatal(e)
	}
	v, e = publishTestHTML(t, s, ctx, v.ID, "<h1>Hello</h1>")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.PublishFiles(ctx, v.ID, t.TempDir(), "missing"); e == nil {
		t.Fatal("broken build published")
	}
	current, _ := s.Get(ctx, v.ID)
	if !current.Published {
		t.Fatal(current)
	}
	after, _ := readTestRecord(s, ctx, v.ID)
	if string(after.Value) != string(d.Value) || after.Revision != 1 {
		t.Fatalf("data overwritten: %+v", after)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := Open(path, filepath.Join(filepath.Dir(path), "projects"))
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	list, e := reopened.List(ctx)
	if e != nil || len(list) != 1 || !list[0].Published {
		t.Fatalf("recovery %+v %v", list, e)
	}
	after, e = readTestRecord(reopened, ctx, v.ID)
	if e != nil || string(after.Value) != string(d.Value) {
		t.Fatalf("data recovery %+v %v", after, e)
	}
}
func TestDataSavesAndMetadataDoNotRequireVersions(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	v, _ := s.Create(ctx, "Trip", "")
	var winners atomic.Int32
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]int{"writer": i})
			saved, e := writeTestRecord(s, ctx, v.ID, recordSnapshot{Value: raw})
			if e == nil && string(saved.Value) != string(raw) {
				t.Error("write returned another save's snapshot")
			}
			if e == nil {
				winners.Add(1)
			} else {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	if winners.Load() != 12 {
		t.Fatalf("%d writes accepted", winners.Load())
	}
	stale := v
	v.Pinned = false
	v, e := s.Update(ctx, v)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Update(ctx, stale); e != nil {
		t.Fatalf("direct metadata update: %v", e)
	}
}
func TestJSONDataLimitPreservesPreviousSave(t *testing.T) {
	s, _ := testStore(t)
	v, _ := s.Create(t.Context(), "JSON", "")
	raw := `{"text":"` + strings.Repeat("x", MaxRecordBytes-len(`{"text":""}`)) + `"}`
	if len(raw) != 256<<10 {
		t.Fatal("wrong boundary fixture")
	}
	if _, e := writeTestRecord(s, t.Context(), v.ID, recordSnapshot{Value: json.RawMessage(raw)}); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{`{"text":"` + strings.Repeat("x", MaxRecordBytes) + `"}`, `null`, `[]`, `{broken}`} {
		if _, e := writeTestRecord(s, t.Context(), v.ID, recordSnapshot{Value: json.RawMessage(bad)}); !(errors.Is(e, ErrInvalid) || errors.Is(e, ErrRecordTooLarge)) {
			t.Fatal("invalid/oversized data accepted", e)
		}
	}
	saved, e := readTestRecord(s, t.Context(), v.ID)
	if e != nil || string(saved.Value) != raw {
		t.Fatal("failed write altered saved JSON", e)
	}
}

// Fixture helpers write/read a real record, shared by publication and metadata tests.
func writeTestRecord(s *Store, ctx context.Context, id string, data recordSnapshot) (recordSnapshot, error) {
	result, err := s.WriteRecords(ctx, id, []RecordMutation{{ChangeID: uuid.NewString(), Operation: "put", Collection: "notes", ID: "main", Value: data.Value}})
	if err != nil {
		return recordSnapshot{}, err
	}
	record := result[0].Record
	return recordSnapshot{Value: record.Value, Revision: record.Position, UpdatedAt: record.UpdatedAt}, nil
}
func readTestRecord(s *Store, ctx context.Context, id string) (recordSnapshot, error) {
	record, err := s.GetRecord(ctx, id, "notes", "main")
	return recordSnapshot{Value: record.Value, Revision: record.Position, UpdatedAt: record.UpdatedAt}, err
}
