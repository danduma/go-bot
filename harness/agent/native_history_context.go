package agent

import (
	"encoding/json"

	sessionformat "kami/harness/session"
)

// ProjectHistoryContext uses the normal model-message projection on a detached,
// committed history cut. Replacements and image offloads are replayed without
// changing the source Session or constructing another live Agent. cuts take out
// what the owner had Kami forget in this Session.
func ProjectHistoryContext(events []sessionformat.Event, cuts *sessionformat.ForgottenCuts, resolveFile NativeFilePathResolver) (sessionformat.Surface, []Message, error) {
	surface, err := sessionformat.FoldModelSurface(events, cuts)
	if err != nil {
		return surface, nil, err
	}
	names := make(map[string]string)
	for _, raw := range surface.Messages {
		var message struct {
			Content []struct{ Type, ID, Name string }
		}
		if err := json.Unmarshal(raw, &message); err != nil {
			return surface, nil, err
		}
		for _, block := range message.Content {
			if block.Type == "tool-call" {
				names[block.ID] = block.Name
			}
		}
	}
	// This text is for a summary, which must not absorb recalled notes. The surface
	// goes back filtered too, because callers match its messages by position.
	surface = filterRecallSurface(surface, true)
	messages, err := nativeSurfaceModelMessages(surface, func(id string) string { return names[id] }, resolveFile, nil)
	return surface, messages, err
}
