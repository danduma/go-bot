package tasks

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// Each request keeps the chat that made it, also when several share a turn, so that every
// one of those chats can hear of the outcome and no other.
func TestAnOutcomeNamesTheChatThatAsked(t *testing.T) {
	hold, open := gate(t)
	root, folder := t.TempDir(), t.TempDir()
	a := &accounts{recordings: map[string][]string{"first": {
		session(t, begin(3), steered(4, 3), steered(5, 3), hold, end(3, "Built."))}}}
	h := start(t, root, a)
	request := func(asker string) Start {
		return Start{Asker: asker, Parent: "app-chat", Place: Place{App: "budget"}, Workspace: folder, Description: asker, Prompt: "For " + asker}
	}
	id := h.begin(request("travel")).Task.ID
	h.begin(request("main"))
	if err := h.Send(t.Context(), Message{Caller: "app-chat", ID: id, Text: "In blue."}); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.late = func(context.Context) error { return errors.New("the Host stops") }
	h.mu.Unlock()
	open()
	eventually(t, "it is built", func() bool { return h.state(id) == "completed" })
	h.stop()
	h = start(t, root, a) // The chat is saved with the request.
	asked := func() (chats []string) {
		for _, news := range h.news() {
			chats = append(chats, news.notice.AskedIn())
		}
		return chats
	}
	eventually(t, "three requests have an outcome", func() bool { return len(h.news()) >= 3 })
	if got := asked()[:3]; !slices.Equal(got, []string{"travel", "main", ""}) {
		t.Fatalf("asked in %q", got)
	}
}
