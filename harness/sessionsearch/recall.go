package sessionsearch

import (
	"context"
	"encoding/json"
)

// Recall reads all indexed chats that fit, most recent first. Unlike the search
// tool's browse/read windows, full-policy recall is not limited to ten chats.
func (i *Index) Recall(ctx context.Context, current string, budget int) (string, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := i.sync(ctx); err != nil {
		return "", err
	}
	rows, err := i.db.QueryContext(ctx, "SELECT session_id, seq, role, body, time FROM messages WHERE session_id <> ? ORDER BY time DESC, session_id, seq DESC", current)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var messages []json.RawMessage
	size := 2
	for rows.Next() {
		var m struct {
			Session   string `json:"session_id"`
			ID        uint64 `json:"id"`
			Role      string `json:"role"`
			Content   string `json:"content"`
			Timestamp int64  `json:"timestamp"`
		}
		if err = rows.Scan(&m.Session, &m.ID, &m.Role, &m.Content, &m.Timestamp); err != nil {
			return "", err
		}
		raw, err := json.Marshal(m)
		if err != nil {
			return "", err
		}
		if size+len(raw)+1 > budget {
			continue
		}
		size += len(raw) + 1
		messages = append(messages, raw)
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	if len(messages) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(messages)
	return string(raw), err
}
