//go:build sim

package host

import (
	"crypto/rand"
	"encoding/binary"
	"io"
	"sync"
	"time"
)

// orderedIDs lets the ids of a simulation sort in the order in which they were
// made. Kami reads conversations in the order of their ids, and sorts by id
// what happened at the same moment, which is common while time stands still.
// With random ids chance would decide in which order the model sees them, and
// two copies of one Host would do different things.
//
// It is what uuid reads its random bytes from. The first six count the real
// milliseconds, so a Host that was stopped or copied continues after its older
// ids. The rest stays random, so two Hosts never make the same one.
type orderedIDs struct {
	mu   sync.Mutex
	last uint64
}

func (o *orderedIDs) Read(id []byte) (int, error) {
	if len(id) != 16 {
		return io.ReadFull(rand.Reader, id)
	}
	o.mu.Lock()
	o.last = max(o.last+1, uint64(time.Now().UnixMilli()))
	order := o.last
	o.mu.Unlock()
	var count [8]byte
	binary.BigEndian.PutUint64(count[:], order)
	copy(id, count[2:])
	_, err := io.ReadFull(rand.Reader, id[6:])
	return len(id), err
}
