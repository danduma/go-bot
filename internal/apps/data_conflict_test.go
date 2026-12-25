package apps

import (
	"sync"
	"testing"
)

func TestConcurrentRecordFieldsBothSurvive(t *testing.T) {
	s, _ := testStore(t)
	app, _ := s.Create(t.Context(), "Shared work", "")
	if _, err := s.WriteRecords(t.Context(), app.ID, []RecordMutation{recordEdit("create", "put", "notes", "1", `{}`)}); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var work sync.WaitGroup
	for i, value := range []string{`{"note":"user edit"}`, `{"status":"background update"}`} {
		work.Go(func() {
			<-start
			if _, err := s.WriteRecords(t.Context(), app.ID, []RecordMutation{recordEdit(string(rune('a'+i)), "patch", "notes", "1", value)}); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	work.Wait()
	record, err := s.GetRecord(t.Context(), app.ID, "notes", "1")
	if err != nil || string(record.Value) != `{"note":"user edit","status":"background update"}` {
		t.Fatal(record, err)
	}
}
