package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	sessionformat "kami/harness/session"
	"kami/internal/durablefs"
	"kami/internal/hostruntime"
	"kami/internal/httpapi"
	"kami/internal/localstate"
)

// readState keeps the last message that the owner has read in each chat. All
// devices share it. What is unread is counted from the chat itself.
type readState struct {
	path   string
	native *hostruntime.NativeHost
	// journal finds the file of a chat that is not running.
	journal func(ctx context.Context, sessionID string) (string, error)
	closed  journalCache[chatReplies]

	// telling is held from a count until the clients have it, so that they never
	// get an older count after a newer one.
	telling sync.Mutex

	mu   sync.Mutex // held for the file and the map only
	read map[string]uint64
}

type chatReplies struct {
	replies []uint64
	last    int64
	events  uint64
}

func openReadState(path string, native *hostruntime.NativeHost, journal func(context.Context, string) (string, error)) (*readState, error) {
	s := &readState{path: path, native: native, journal: journal, read: map[string]uint64{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &s.read)
	}
	if err != nil {
		return nil, fmt.Errorf("open what was read: %w", err)
	}
	if s.read == nil {
		s.read = map[string]uint64{}
	}
	return s, nil
}

func (s *readState) replies(ctx context.Context, id string) (chatReplies, error) {
	load := func() (chatReplies, error) {
		window, err := s.native.SessionHistoryWindow(ctx, id, sessionformat.HistoryRequest{Kind: sessionformat.HistoryState})
		if err != nil {
			return chatReplies{}, err
		}
		var marks sessionformat.ChatMarks
		if raw := window.Views[sessionformat.ChatMarksView]; len(raw) > 0 {
			if err := json.Unmarshal(raw, &marks); err != nil {
				return chatReplies{}, err
			}
		}
		return chatReplies{replies: marks.Replies, last: marks.LastMessageAt, events: window.Count}, nil
	}
	if _, live := s.native.Session(id); live {
		return load()
	}
	path, err := s.journal(ctx, id)
	if err != nil {
		return chatReplies{}, err
	}
	return s.closed.read(path, load)
}

func (s *readState) Read(ctx context.Context, id string) (httpapi.ChatRead, error) {
	chat, err := s.replies(ctx, id)
	if err != nil {
		return httpapi.ChatRead{}, err
	}
	s.mu.Lock()
	seq, known := s.read[id]
	s.mu.Unlock()
	state := httpapi.ChatRead{ChatUnread: httpapi.ChatUnread{Unread: len(chat.replies)}}
	if known {
		state.ReadSeq = &seq
		for _, reply := range chat.replies {
			if reply <= seq {
				state.Unread--
			}
		}
	}
	if chat.last > 0 {
		at := time.UnixMilli(chat.last).UTC()
		state.LastMessageAt = &at
	}
	return state, nil
}

func (s *readState) MarkRead(ctx context.Context, id string, seq uint64) (httpapi.ChatRead, error) {
	s.telling.Lock()
	defer s.telling.Unlock()
	chat, err := s.replies(ctx, id)
	if err != nil {
		return httpapi.ChatRead{}, err
	}
	changed := false
	if chat.events > 0 {
		// What is not written yet cannot have been read.
		if changed, err = s.advance(id, min(seq, chat.events-1)); err != nil {
			return httpapi.ChatRead{}, err
		}
	}
	state, err := s.Read(ctx, id)
	if err == nil && changed {
		s.native.PublishSessionEvent(id, "chat.read", state)
	}
	return state, err
}

func (s *readState) advance(id string, seq uint64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if before, known := s.read[id]; known && seq <= before {
		return false, nil // A slow device is behind the others.
	}
	next := maps.Clone(s.read)
	next[id] = seq
	return true, s.saveLocked(next)
}

func (s *readState) saveLocked(next map[string]uint64) error {
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := durablefs.EnsureDirectory(filepath.Dir(s.path)); err != nil {
		return err
	}
	if err := localstate.WritePrivate(s.path, data); err != nil {
		return err
	}
	s.read = next
	return nil
}

// deleted drops what is kept about a chat that the owner deleted.
func (s *readState) deleted(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.read[id]; !known {
		return nil
	}
	next := maps.Clone(s.read)
	delete(next, id)
	return s.saveLocked(next)
}

// follow tells the clients the new count when a message of the chat is saved.
func (s *readState) follow(runtime *hostruntime.NativeRuntime) {
	id, before := runtime.Identity.SessionID, runtime.EventsSaved
	runtime.EventsSaved = func(ctx context.Context, events []sessionformat.Event) {
		if before != nil {
			before(ctx, events)
		}
		if slices.ContainsFunc(events, func(event sessionformat.Event) bool {
			return event.Type == "assistant/message" || event.Type == "user/message"
		}) {
			s.tell(ctx, id)
		}
	}
}

func (s *readState) tell(ctx context.Context, id string) {
	s.telling.Lock()
	defer s.telling.Unlock()
	state, err := s.Read(ctx, id)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("count unread messages", "session", id, "error", err)
		}
		return
	}
	s.native.PublishSessionEvent(id, "chat.read", state)
}
