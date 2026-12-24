//go:build sim

package sessiontitle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"kami/harness/agent"
	"kami/harness/failure"
)

func TestATitleThatIsNoneIsAFailure(t *testing.T) {
	BeforeAnswer.Store(true)
	t.Cleanup(func() { BeforeAnswer.Store(false); failure.Receiver.Store(nil) })
	for name, c := range map[string]struct {
		generate Generate
		want     string
	}{
		"good":    {func(context.Context, agent.ModelRoute, string) (string, error) { return "Trip", nil }, ""},
		"empty":   {func(context.Context, agent.ModelRoute, string) (string, error) { return " \n", nil }, "empty"},
		"refused": {func(context.Context, agent.ModelRoute, string) (string, error) { return "", errors.New("refused") }, "refused"},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			receive := func(text string) { got = append(got, text) }
			failure.Receiver.Store(&receive)
			s, v := newSession(t, c.generate)
			human(t, s, "user", "Plan a trip to Lisbon")
			v.Start(agent.ModelRoute{Provider: "p", Model: "m"})
			if c.want == "" && len(got) == 0 {
				return
			}
			if c.want == "" || len(got) != 1 || !strings.Contains(got[0], "the title of chat titles failed") || !strings.Contains(got[0], c.want) {
				t.Errorf("%q, want %q", got, c.want)
			}
		})
	}
}

// The owner's own title ends the search for one.
func TestARenamedChatHasNoFailedTitle(t *testing.T) {
	var got []string
	receive := func(text string) { got = append(got, text) }
	failure.Receiver.Store(&receive)
	t.Cleanup(func() { failure.Receiver.Store(nil) })
	asked := make(chan struct{})
	s, v := newSession(t, func(ctx context.Context, _ agent.ModelRoute, _ string) (string, error) {
		close(asked)
		<-ctx.Done()
		return "", ctx.Err()
	})
	human(t, s, "user", "Plan a trip to Lisbon")
	v.Start(agent.ModelRoute{Provider: "p", Model: "m"})
	<-asked
	if _, err := v.Rename(t.Context(), "Lisbon"); err != nil {
		t.Fatal(err)
	}
	v.Close()
	if len(got) != 0 {
		t.Errorf("%q", got)
	}
}
