//go:build sim

package sessiontitle

import (
	"context"
	"testing"
	"time"

	"kami/harness/agent"
)

func TestTheAnswerWaitsForTheTitle(t *testing.T) {
	BeforeAnswer.Store(true)
	t.Cleanup(func() { BeforeAnswer.Store(false) })
	s, v := newSession(t, func(context.Context, agent.ModelRoute, string) (string, error) {
		time.Sleep(20 * time.Millisecond)
		return "Trip to Lisbon", nil
	})
	human(t, s, "user", "Plan a trip to Lisbon")
	v.Start(agent.ModelRoute{Provider: "p", Model: "m"})
	if title := titleOf(t, s); title == nil || title.Title != "Trip to Lisbon" {
		t.Fatalf("%+v", title)
	}
}
