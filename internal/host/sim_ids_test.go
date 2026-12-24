//go:build sim

package host

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSimulatedIDsSortByAge(t *testing.T) {
	ids, before := new(orderedIDs), ""
	for i := range 100 {
		if i == 50 {
			// A Host that is started again. That takes longer than its last ids
			// were ahead of the time.
			time.Sleep(100 * time.Millisecond)
			ids = new(orderedIDs)
		}
		id, err := uuid.NewRandomFromReader(ids)
		if err != nil {
			t.Fatal(err)
		}
		if id.Version() != 4 || id.String() <= before {
			t.Fatalf("id %d: %s after %s", i, id, before)
		}
		before = id.String()
	}
	one, _ := uuid.NewRandomFromReader(new(orderedIDs))
	other, _ := uuid.NewRandomFromReader(new(orderedIDs))
	if one.String()[24:] == other.String()[24:] {
		t.Fatalf("two Hosts made %s and %s", one, other)
	}
}
