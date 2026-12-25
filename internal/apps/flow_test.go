package apps

import "testing"

func TestRecordFieldsMergeAndNullIsPreserved(t *testing.T) {
	s, _ := testStore(t)
	app, _ := s.Create(t.Context(), "Trip", "")
	for _, m := range []RecordMutation{
		recordEdit("first", "put", "trip", "1", `{"itinerary":[{"id":"flight","note":"Keep this"}],"settings":{"dense":false},"free":null}`),
		recordEdit("next", "patch", "trip", "1", `{"reading":{"books":[1,true,null]},"settings":"now a string"}`),
		recordEdit("empty", "patch", "trip", "1", `{}`),
	} {
		if _, err := s.WriteRecords(t.Context(), app.ID, []RecordMutation{m}); err != nil {
			t.Fatal(err)
		}
	}
	record, err := s.GetRecord(t.Context(), app.ID, "trip", "1")
	if err != nil || string(record.Value) != `{"free":null,"itinerary":[{"id":"flight","note":"Keep this"}],"reading":{"books":[1,true,null]},"settings":"now a string"}` {
		t.Fatal(record, err)
	}
}
