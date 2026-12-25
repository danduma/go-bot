package hostruntime

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestAnOutcomeArrivesOnceAndAQuietOneStartsNoTurn(t *testing.T) {
	host, _ := lifecycleFileHost(t)
	chat := uuid.NewString()
	runtime, err := host.Activate(t.Context(), chat, false)
	if err != nil {
		t.Fatal(err)
	}
	quiet, loud := uuid.NewString(), uuid.NewString()
	for range 2 {
		if err := host.DeliverOutcome(t.Context(), chat, quiet, "It was withdrawn.", true); err != nil {
			t.Fatal(err)
		}
	}
	if inbox := runtime.live.Session.Inbox(); len(inbox.NextStep) != 1 || inbox.StartsTurn() || runtime.OpenTurn() != 0 {
		t.Fatalf("%+v", inbox)
	}
	for range 2 {
		if err := host.DeliverOutcome(t.Context(), chat, loud, "It was made.", false); err != nil {
			t.Fatal(err)
		}
	}
	waitNativeTurn(t, runtime, 1)
	if err := host.DeliverOutcome(t.Context(), chat, loud, "It was made.", false); err != nil {
		t.Fatal(err)
	}
	events, err := runtime.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	said := map[string]int{}
	for _, event := range events {
		for _, text := range []string{"It was withdrawn.", "It was made."} {
			if event.Type == "user/message" && strings.Contains(string(event.Data), text) {
				said[text]++
			}
		}
	}
	if said["It was withdrawn."] != 1 || said["It was made."] != 1 {
		t.Fatal(said)
	}
}

func TestAnOutcomeForADeletedChatIsDropped(t *testing.T) {
	host, _ := lifecycleFileHost(t)
	if err := host.DeliverOutcome(t.Context(), uuid.NewString(), uuid.NewString(), "It was made.", false); err != nil {
		t.Fatal(err)
	}
	host.Archived = func(string) (bool, error) { return true, nil }
	if err := host.DeliverOutcome(t.Context(), uuid.NewString(), uuid.NewString(), "It was made.", false); err != nil {
		t.Fatal(err)
	}
}
