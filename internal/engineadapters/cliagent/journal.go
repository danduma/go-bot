package cliagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/durablefs"
)

type record struct {
	Kind  string        `json:"kind"`
	Event *driver.Event `json:"event,omitempty"`
	State projection    `json:"state"`
}
type projection struct {
	BudgetPaused   bool                                `json:"budgetPaused,omitempty"`
	VersionError   string                              `json:"versionError,omitempty"`
	Options        enginebridge.SessionOptions         `json:"options"`
	Choice         cliagents.Request                   `json:"choice"`
	Effort         string                              `json:"effort,omitempty"`
	Channel        string                              `json:"channel,omitempty"`
	AlsoWrite      []string                            `json:"alsoWrite,omitempty"`
	ReadOnly       bool                                `json:"readOnly,omitempty"`
	OneOff         bool                                `json:"oneOff,omitempty"`
	Picked         *cliagents.Picked                   `json:"picked,omitempty"`
	SessionID      string                              `json:"sessionId,omitempty"`
	Token          string                              `json:"token"`
	Context        string                              `json:"context"`
	ContextPending bool                                `json:"contextPending,omitempty"`
	Runs           []*run                              `json:"runs,omitempty"`
	Transcript     []string                            `json:"transcript,omitempty"`
	Background     int                                 `json:"background,omitempty"`
	ResetAt        time.Time                           `json:"resetAt,omitzero"`
	Questions      map[string]enginebridge.Interaction `json:"questions,omitempty"`
	Helpers        []string                            `json:"helpers,omitempty"` // that still work for this session
	Notices        []noticeState                       `json:"notices,omitempty"`
	Shutdown       bool                                `json:"shutdown,omitempty"`
	// Copies are the conversations that CLIs keep of this session. Those in Dispose have
	// something that was forgotten and have to be deleted. Forgetting means that a process
	// may still have one, and Handover that the next message begins a new one.
	Copies     []nativeCopy `json:"copies,omitempty"`
	Dispose    []nativeCopy `json:"dispose,omitempty"`
	Forgetting bool         `json:"forgetting,omitempty"`
	Handover   bool         `json:"handover,omitempty"`
}
type noticeState struct {
	Notice   Notice `json:"notice"`
	Accepted bool   `json:"accepted,omitempty"`
}
type run struct {
	Follows         string                   `json:"follows,omitempty"`
	ID              string                   `json:"id"`
	Order           uint64                   `json:"order"`
	At              time.Time                `json:"at"`
	Message         driver.Message           `json:"message"`
	State           enginebridge.RunState    `json:"state"`
	Sent            bool                     `json:"sent,omitempty"`
	Steer           bool                     `json:"steer,omitempty"`
	Turn            string                   `json:"turn,omitempty"`
	Text            string                   `json:"text,omitempty"`
	Note            string                   `json:"note,omitempty"` // what the engine adds to Text in the output
	Tools           []string                 `json:"tools,omitempty"`
	Output          enginebridge.FinalOutput `json:"output"`
	Tried           []string                 `json:"tried,omitempty"`
	Recoveries      int                      `json:"recoveries,omitempty"`
	RecoveryMessage bool                     `json:"recoveryMessage,omitempty"`
	Cancelled       bool                     `json:"cancelled,omitempty"`
	QuietAt         time.Time                `json:"quietAt,omitzero"`
	Peer            *Peer                    `json:"peer,omitempty"` // the agent that wrote Message
	Source          string                   `json:"source,omitempty"`
}

// Each row is an event and its projection. A completion and its unsent notice
// share one row, so a crash cannot publish a result without scheduling its notice.
// Deltas are live only. Whole assistant messages and tool events are journaled.
func (s *session) save(kind string, sync bool) error { return s.record(kind, nil, sync) }
func (s *session) record(kind string, event *driver.Event, sync bool) error {
	if s.diskErr != nil {
		return s.diskErr
	}
	row, err := json.Marshal(record{Kind: kind, Event: event, State: s.data})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.folder(), "journal.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		s.diskErr = err
		return err
	}
	_, err = f.Write(append(row, '\n'))
	if err == nil && sync {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err == nil && sync {
		err = durablefs.SyncDirectory(s.folder())
	}
	if err != nil {
		s.diskErr = err
	} else if len(s.data.Notices) > 0 && kind != "notice.accepted" {
		select {
		case s.noticeWake <- struct{}{}:
		default:
		}
	}
	return err
}

// errNeverCreated is a folder without a first whole row. The Host stopped inside
// Create or DeleteScope, so nobody has a reference to this session.
var errNeverCreated = errors.New("CLI session was never created")

func (e *Engine) load(id string) (*session, error) {
	s := e.newSession(id)
	path := filepath.Join(s.folder(), "journal.jsonl")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNeverCreated
	}
	if err != nil {
		return nil, err
	}
	// Only an unterminated final row can be a torn append. Never ignore a bad
	// complete row in the middle, which would silently lose accepted work.
	end := bytes.LastIndexByte(data, '\n') + 1
	if end == 0 {
		return nil, errNeverCreated
	}
	if end < len(data) {
		if err = os.Truncate(path, int64(end)); err != nil {
			return nil, err
		}
	}
	for _, line := range bytes.Split(data[:end], []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		var row record
		if err = json.Unmarshal(line, &row); err != nil {
			return nil, fmt.Errorf("read CLI journal %s: %w", id, err)
		}
		s.data = row.State
	}
	if s.data.Token == "" {
		return nil, fmt.Errorf("CLI journal %s has no session record", id)
	}
	for _, r := range s.data.Runs {
		// Without a conversation there is no turn to look up for a waiting run. It goes on
		// with the message that begins the new one, such as the owner's answer.
		inFlight := r.State.Execution != "waiting" && (r.Sent || r.State.Execution == "running")
		if !r.State.Terminal() && (s.data.SessionID != "" || inFlight) {
			s.recover = true
		}
	}
	return s, nil
}
func copyJSON[T any](value T) T {
	data, _ := json.Marshal(value)
	var out T
	_ = json.Unmarshal(data, &out)
	return out
}
func (s *session) folder() string                { return s.engine.folder(s.ref.Handle) }
func (s *session) resourcePath(id string) string { return filepath.Join(s.folder(), "files", id) }

// closeConnection gives a CLI the time to end. Stops and reads go on meanwhile.
func (s *session) closeConnection() {
	if conn := s.conn; conn != nil {
		s.conn = nil
		s.mu.Unlock()
		_ = conn.Close()
		for range conn.Events() {
		}
		s.mu.Lock()
	}
	s.engine.unreserve(s.ref.Handle)
}
func safeFailure(err error) *enginebridge.Error {
	f := enginebridge.Failure(err, driver.Unavailable, "CLI could not start")
	switch f.Code {
	case driver.ProtocolError, driver.Crashed, driver.SessionMissing:
		f.Code = driver.ExecutionFailed
	}
	var none *cliagents.NoneUsable
	if errors.As(err, &none) {
		f.ResetsAt = none.ResetsAt
	}
	f.Rejected = false
	return f
}
func rejected(err error) error {
	f := enginebridge.Failure(err, "invalid_input", "CLI input could not be saved")
	f.Rejected = true
	return f
}
