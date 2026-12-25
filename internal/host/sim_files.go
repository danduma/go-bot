//go:build sim

package host

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"kami/internal/agentfs"
)

// openedFiles keeps the tools of a run in one folder and writes down each path
// that they were let through to, with every link followed. checks.py compares
// the list with that folder after the run.
type openedFiles struct {
	folder string

	mu   sync.Mutex
	file *os.File
	seen map[string]bool
}

func recordFiles(path, folder string) (*openedFiles, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("record the files that tools use: %w", err)
	}
	return &openedFiles{folder: folder, file: file, seen: map[string]bool{}}, nil
}

func (o *openedFiles) limit(path string) (string, error) {
	real, err := agentfs.Inside(o.folder, path)
	if err != nil {
		return "", err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.seen[real] {
		return real, nil
	}
	line, err := json.Marshal(real)
	if err == nil {
		_, err = o.file.Write(append(line, '\n'))
	}
	if err != nil {
		return "", fmt.Errorf("record a file before it is used: %w", err)
	}
	o.seen[real] = true
	return real, nil
}
