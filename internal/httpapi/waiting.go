package httpapi

import (
	"context"
	"log/slog"
	"os"
	"sync"

	"kami/harness/interaction"
	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
)

// ChatQuestion is a question that waits for the owner, with the chat it is in.
type ChatQuestion struct {
	SessionID string `json:"sessionId"`
	interaction.Pending
}

// WaitingQuestions finds the open questions of all personal chats. What it read of
// a chat that is not loaded is kept until the chat's journal changes.
type WaitingQuestions struct {
	Host *hostruntime.NativeHost

	mu   sync.Mutex
	cold map[string]coldQuestions
}

type coldQuestions struct {
	info      os.FileInfo
	questions []interaction.Pending
}

func (w *WaitingQuestions) List(ctx context.Context) ([]ChatQuestion, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out, cold, cursor := []ChatQuestion{}, map[string]coldQuestions{}, ""
	for {
		page, err := w.Host.List(ctx, cursor, 100)
		if err != nil {
			return nil, err
		}
		for _, chat := range page.Sessions {
			questions, err := w.of(ctx, chat.ID, cold)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil { // One damaged chat does not hide the others.
				slog.Warn("read the questions of a chat", "session", chat.ID, "error", err)
				continue
			}
			for _, question := range questions {
				out = append(out, ChatQuestion{chat.ID, question})
			}
		}
		if cursor = page.NextCursor; cursor == "" {
			w.cold = cold
			return out, nil
		}
	}
}

func (w *WaitingQuestions) of(ctx context.Context, id string, cold map[string]coldQuestions) ([]interaction.Pending, error) {
	if runtime, ok := w.Host.Session(id); ok {
		if questions, err := runtime.PendingQuestions(); err == nil {
			return questions, nil
		}
	}
	// Taken before reading: a change made meanwhile leads to another read.
	info, err := w.Host.SessionLogInfo(id)
	if err != nil {
		return nil, err
	}
	row, found := w.cold[id]
	if !found || row.info.Size() != info.Size() || !row.info.ModTime().Equal(info.ModTime()) {
		window, err := w.Host.SessionHistoryWindow(ctx, id, sessionformat.HistoryRequest{Kind: sessionformat.HistoryState})
		if err != nil {
			return nil, err
		}
		if row.questions, err = historyQuestions(window, true); err != nil {
			return nil, err
		}
		row.info = info
	}
	cold[id] = row
	return row.questions, nil
}
