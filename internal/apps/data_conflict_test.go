package apps

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

func TestConcurrentDataWritesProtectObservedVersion(t *testing.T) {
	store, _ := testStore(t)
	row, err := store.Create(t.Context(), "Shared work", "")
	if err != nil {
		t.Fatal(err)
	}
	base, err := store.ReadData(t.Context(), row.ID)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, value := range []string{`{"note":"user edit"}`, `{"status":"background update"}`} {
		wg.Go(func() {
			<-start
			_, err := store.WriteDataAtRevision(t.Context(), row.ID, Data{Value: json.RawMessage(value), Revision: base.Revision})
			results <- err
		})
	}
	close(start)
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrDataConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
	}
	// The loser can reread, merge, and save without losing the winner's edit.
	current, err := store.ReadData(t.Context(), row.ID)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	_ = json.Unmarshal(current.Value, &value)
	value["merged"] = true
	current.Value, _ = json.Marshal(value)
	saved, err := store.WriteDataAtRevision(t.Context(), row.ID, current)
	if err != nil || saved.Revision != 2 {
		t.Fatalf("merged save: %+v %v", saved, err)
	}
	if _, err := store.WriteDataAtRevision(t.Context(), row.ID, base); !errors.Is(err, ErrDataConflict) {
		t.Fatalf("stale update accepted: %v", err)
	}
}
