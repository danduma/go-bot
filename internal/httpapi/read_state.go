package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"kami/internal/hostruntime"
	"kami/internal/topics"
)

// ChatRead is how far the owner has read in a chat, and what is left. It is the
// data of a chat.read event.
type ChatRead struct {
	// ReadSeq is absent until a device has reported one.
	ReadSeq *uint64 `json:"readSeq,omitempty"`
	ChatUnread
}

// ChatUnread is the part that lists of chats show.
type ChatUnread struct {
	Unread        int        `json:"unread"`
	LastMessageAt *time.Time `json:"lastMessageAt,omitempty"`
}

// ReadState keeps what the owner has read, for all devices together.
type ReadState interface {
	Read(ctx context.Context, sessionID string) (ChatRead, error)
	// MarkRead says that the owner has read up to seq. A lower one than before
	// changes nothing.
	MarkRead(ctx context.Context, sessionID string, seq uint64) (ChatRead, error)
}

// listedUnread leaves the mark out for a chat that cannot be read, so that one
// damaged chat does not take the list away.
func listedUnread(ctx context.Context, options NativeWorkerHTTPOptions, id string) ChatUnread {
	if options.ReadState == nil {
		return ChatUnread{}
	}
	state, err := options.ReadState.Read(ctx, id)
	if err != nil && ctx.Err() == nil {
		slog.Warn("count unread messages", "session", id, "error", err)
	}
	return state.ChatUnread
}

// listedTopic has the marks of the topic's lasting chat, which can be too old
// for the first page of chats.
type listedTopic struct {
	topics.TopicDuties
	ChatUnread
}

func listedTopics(ctx context.Context, options NativeWorkerHTTPOptions, rows []topics.TopicDuties) []listedTopic {
	listed := make([]listedTopic, len(rows))
	for i, row := range rows {
		listed[i] = listedTopic{row, listedUnread(ctx, options, row.SessionID)}
	}
	return listed
}

func serveMarkRead(w http.ResponseWriter, r *http.Request, host *hostruntime.NativeHost, options NativeWorkerHTTPOptions, id string) {
	var input struct {
		Seq *uint64 `json:"seq"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&input) != nil || input.Seq == nil {
		writeSessionJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_read_position"})
		return
	}
	err := host.CheckScheduleTarget(r.Context(), id)
	var state ChatRead
	if err == nil {
		if options.ReadState == nil {
			err = errors.New("read positions are not kept here")
		} else {
			state, err = options.ReadState.MarkRead(r.Context(), id, *input.Seq)
		}
	}
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, hostruntime.ErrHostSessionArchived):
		http.NotFound(w, r)
	case err != nil:
		slog.Warn("save what was read", "session", id, "error", err)
		writeSessionJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "read_position_failed"})
	default:
		writeSessionJSON(w, http.StatusOK, state)
	}
}
