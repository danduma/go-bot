package host

import (
	"os"
	"sync"
)

// journalCache keeps what was read from a stored chat, such as its title, until
// its journal changes, so listing chats does not read every journal again.
type journalCache[T any] struct {
	mu   sync.Mutex
	rows map[string]journalRow[T]
}

type journalRow[T any] struct {
	info  os.FileInfo
	value T
}

func (c *journalCache[T]) read(path string, load func() (T, error)) (T, error) {
	var none T
	// Taken before loading: a change made meanwhile leads to another read.
	info, err := os.Stat(path)
	if err != nil {
		return none, err
	}
	c.mu.Lock()
	row, found := c.rows[path]
	c.mu.Unlock()
	if found && os.SameFile(row.info, info) && row.info.Size() == info.Size() && row.info.ModTime().Equal(info.ModTime()) {
		return row.value, nil
	}
	value, err := load()
	if err != nil {
		return none, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rows == nil {
		c.rows = map[string]journalRow[T]{}
	}
	c.rows[path] = journalRow[T]{info, value}
	return value, nil
}
