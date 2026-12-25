package hostruntime

import "kami/internal/cards"

// WaitingDrafts lists the messages in one chat that wait for the owner to send them.
func (h *NativeHost) WaitingDrafts(sessionID string) ([]cards.Draft, error) {
	drafts := []cards.Draft{}
	if h.Drafts == nil {
		return drafts, nil
	}
	found, err := h.Drafts(sessionID)
	return append(drafts, found...), err
}

// DraftsChanged sends the connected clients the drafts of one chat as they are now.
// Call it after a draft was saved, edited, answered or withdrawn.
func (h *NativeHost) DraftsChanged(sessionID string) error {
	h.draftsMu.Lock()
	defer h.draftsMu.Unlock()
	drafts, err := h.WaitingDrafts(sessionID)
	if err != nil {
		return err
	}
	h.PublishSessionEvent(sessionID, "drafts.state", map[string]any{"drafts": drafts})
	return nil
}
