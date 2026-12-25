//go:build sim

package asof

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"kami/internal/connectors/asof/asoftest"
)

// The list for the check after a run and the answers that Kami gets must say the
// same: each version of an entry is there from its moment on, and not before.
func TestWhatIsKnownIsWhatIsServed(t *testing.T) {
	was, soon, later := today.Add(-10*day), today.Add(5*day), today.Add(2*day)
	next := soon.Add(7 * day)
	mail := message(today.Add(-2*day), 1, 1, "bob@example.com", "Invitation", "x", "INBOX")
	original := func(at time.Time) string {
		return fmt.Sprintf(`"recurringEventId":"gym","originalStartTime":{"dateTime":%q}`, at.Format(time.RFC3339))
	}
	first := entry("gym_0", was, was, soon, original(soon))
	moved := entry("gym_1", was, later, next.Add(hour), original(next))
	a := asoftest.Account{Until: today.Add(4 * day), Mail: []asoftest.Mail{mail}, Events: []string{
		entry("same", was, was, soon), entry("later", today, today, soon), entry("renamed", was, later, soon),
		entry("moved", was, later, soon), entry("deleted", was, today, soon, `"status":"cancelled"`),
		entry("gym", was, was, soon, `"recurrence":["RRULE:FREQ=WEEKLY;COUNT=2"]`), moved,
		entry("team", was, later, soon, `"recurrence":["RRULE:FREQ=WEEKLY;COUNT=2"]`),
	}, Instances: []string{first, moved}, Invitations: map[string]string{
		mail.ID: fmt.Sprintf(invited, "REQUEST", "moved", ":20210315T100000Z", ":20210315T110000Z", ""),
	}}
	path := a.Save(t)
	var out bytes.Buffer
	if err := Known(path, &out); err != nil {
		t.Fatal(err)
	}
	known := map[string]int64{}
	lines := json.NewDecoder(&out)
	for lines.More() {
		var line struct {
			Since int64           `json:"since"`
			Body  json.RawMessage `json:"body"`
		}
		if err := lines.Decode(&line); err != nil {
			t.Fatal(err)
		}
		known[string(line.Body)] = line.Since
	}
	f := open(t, a)
	served := map[string]int64{}
	for now := was.Add(-day); now.Before(a.Until); now = now.Add(hour) {
		for _, query := range []string{"", "&singleEvents=true"} {
			items, _ := f.get(t, now, calendarURL+"calendars/primary/events?maxResults=2500&showDeleted=true"+query)["items"].([]any)
			for _, item := range items {
				raw, _ := json.Marshal(item)
				if _, found := served[string(raw)]; !found {
					served[string(raw)] = now.UnixMilli()
				}
			}
		}
	}
	if len(served) < 10 {
		t.Fatal("too little to compare", len(served))
	}
	for body, since := range known {
		if at, found := served[body]; !found || at != since {
			t.Errorf("known since %d, served since %d: %s", since, at, body)
		}
	}
	for body := range served {
		if _, found := known[body]; !found {
			t.Error("served, but not known:", body)
		}
	}
}
