package executor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const defaultBrowserRoot = "/tmp/agent-browser"

// Keep the socket path short enough for the CLI's named Unix sockets. The
// owner file lets the plugin discover the full Session identity independently.
func browserEnvironment(root, sessionID string) ([]string, error) {
	digest := sha256.Sum256([]byte(sessionID))
	directory := filepath.Join(root, hex.EncodeToString(digest[:8]))
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	owner := filepath.Join(directory, "owner.json")
	data, _ := json.Marshal(struct {
		SessionID string `json:"agentSessionId"`
	}{sessionID})
	if err := claim(owner, data); err != nil {
		return nil, err
	}
	return []string{"AGENT_BROWSER_SOCKET_DIR=" + directory, "AGENT_BROWSER_CONTENT_BOUNDARIES=1", "AGENT_BROWSER_MAX_OUTPUT=20000"}, nil
}

// claim writes a file that nobody ever sees half written: another process may
// be starting the same Session, and this one may be killed at any moment.
func claim(owner string, data []byte) error {
	existing, err := os.ReadFile(owner)
	if errors.Is(err, os.ErrNotExist) {
		file, err := os.CreateTemp(filepath.Dir(owner), ".owner-*")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		_, err = file.Write(data)
		if err = errors.Join(err, file.Close()); err != nil {
			return err
		}
		if err := os.Link(file.Name(), owner); err == nil || !errors.Is(err, os.ErrExist) {
			return err
		}
		existing, err = os.ReadFile(owner) // Someone else was first.
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if string(existing) != string(data) {
		return fmt.Errorf("browser directory owner mismatch")
	}
	return nil
}
