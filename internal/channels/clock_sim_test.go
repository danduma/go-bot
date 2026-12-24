//go:build sim

package channels

import (
	"testing"
	"time"

	"kami/harness/clock"
)

func TestChannelDatesFollowTheSimulatedClock(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	f := openFixture(t, 4000) // Not parallel: the clock belongs to the whole process.
	advance := func(to time.Time) {
		t.Helper()
		if err := clock.Advance(t.Context(), to, nil); err != nil {
			t.Fatal(err)
		}
	}
	if view, err := f.service.Overview(); err != nil || !view.Connections[0].CreatedAt.Equal(start) {
		t.Fatalf("%+v %v", view, err)
	}
	f.pair()
	joined := start.Add(24 * time.Hour)
	advance(joined)
	f.chat.write(t, Incoming{Chat: team, From: bob, Joined: true})
	f.expect("1", "What do you want me to do there?")
	f.eventually("the question to be recorded", func() bool { return !f.channel("-5").AskedAt.IsZero() })
	if ch := f.channel("-5"); !ch.CreatedAt.Equal(joined) || !ch.AskedAt.Equal(joined) {
		t.Fatalf("%+v", ch)
	}
	wrote := joined.Add(5 * time.Hour)
	advance(wrote)
	f.chat.write(t, Incoming{ID: "1", Chat: dm, From: ada, Text: "hello"})
	f.expect("1", "echo [addressed to you] hello")
	f.idle("1")
	messages := func() (stamps map[string]int64) {
		stamps = map[string]int64{}
		rows, err := f.service.store.db.Query("SELECT text, at FROM messages WHERE channel=?", f.channel("1").ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var text string
			var at int64
			if err := rows.Scan(&text, &at); err != nil {
				t.Fatal(err)
			}
			stamps[text] = at
		}
		return stamps
	}
	f.eventually("the answer to be recorded", func() bool { _, ok := messages()["echo [addressed to you] hello"]; return ok })
	stamps := messages()
	for _, text := range []string{"hello", "echo [addressed to you] hello"} {
		if stamps[text] != wrote.UnixMilli() && stamps[text] != wrote.Unix() {
			t.Errorf("%q is stamped %d, want %s", text, stamps[text], wrote)
		}
	}
}
