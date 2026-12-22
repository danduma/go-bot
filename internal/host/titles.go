package host

import (
	"os"
	"sync"
)

// titleCache keeps the title of a stored chat until its journal changes, so
// listing chats does not read every journal again.
type titleCache struct {
	mu   sync.Mutex
	rows map[string]titleRow
}

type titleRow struct {
	info  os.FileInfo
	title string
}

func (c *titleCache) read(path string, load func() (string, error)) (string, error) {
	// Taken before loading: a change made meanwhile leads to another read.
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	row, found := c.rows[path]
	c.mu.Unlock()
	if found && os.SameFile(row.info, info) && row.info.Size() == info.Size() && row.info.ModTime().Equal(info.ModTime()) {
		return row.title, nil
	}
	title, err := load()
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rows == nil {
		c.rows = map[string]titleRow{}
	}
	c.rows[path] = titleRow{info, title}
	return title, nil
}
