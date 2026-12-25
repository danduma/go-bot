package connectors

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/harness/memory"
	"kami/thirdparty/accounts"
)

func TestNarrowCalendarGrantsKeepClashHistoryPrivate(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"work", "personal"} {
		if err := f.store.add(Connection{ID: id, Service: "google", Method: App, Access: ReadOnly, Index: []string{"calendar"}}); err != nil {
			t.Fatal(err)
		}
	}
	meeting := accounts.Item{ID: "personal/dentist", Title: "Dentist", At: time.Date(2027, 3, 14, 10, 0, 0, 0, time.UTC)}
	meeting.Ends = meeting.At.Add(time.Hour)
	if err := f.store.put("personal", "calendar", meeting, 1); err != nil {
		t.Fatal(err)
	}
	folder := memory.NewFolder(t.TempDir())
	state := filepath.Join(t.TempDir(), "clashes.json")
	folder.State = state
	source := memory.Source{Zone: time.UTC, Calendar: f.Calendar(Scope{All: true})}
	save := func(note memory.Note, want int) string {
		t.Helper()
		path, clashes, err := folder.Save(t.Context(), note, source)
		if err != nil || len(clashes) != want {
			t.Fatalf("clashes=%+v, error=%v, want %d clashes", clashes, err, want)
		}
		return path
	}
	trip := save(memory.Note{Type: "Commitment", Title: "Lisbon", Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16", Body: "Trip"}, 1)
	source.Calendar = f.Calendar(Scope{Connections: []string{"work"}})
	from := meeting.At.Add(-time.Hour)
	entries, err := folder.Overlapping(t.Context(), source.Calendar, from, meeting.Ends)
	if err != nil || len(entries) != 1 || entries[0].Path != trip {
		t.Fatalf("narrow grant disclosed calendar entries: %+v, %v", entries, err)
	}
	save(memory.Note{Path: trip, Add: "Hotel booked."}, 0)
	// Reopening the folder must keep the warning history, without returning hidden entries.
	folder = memory.NewFolder(folder.Root())
	folder.State = state
	source.Calendar = f.Calendar(Scope{All: true})
	save(memory.Note{Path: trip, Add: "Flight booked."}, 0)
	meeting.At, meeting.Ends = meeting.At.Add(time.Hour), meeting.Ends.Add(time.Hour)
	if err := f.store.put("personal", "calendar", meeting, 2); err != nil {
		t.Fatal(err)
	}
	save(memory.Note{Path: trip, Add: "Seat booked."}, 1)
	save(memory.Note{Path: trip, Add: "Gate known."}, 0)
	// A visible event becoming free resolves its clash.
	meeting.Free = true
	if err := f.store.put("personal", "calendar", meeting, 3); err != nil {
		t.Fatal(err)
	}
	save(memory.Note{Path: trip, Add: "Meeting no longer needs me."}, 0)
	meeting.Free = false
	if err := f.store.put("personal", "calendar", meeting, 4); err != nil {
		t.Fatal(err)
	}
	save(memory.Note{Path: trip, Add: "Meeting needs me again."}, 1)
}

func TestTheCalendarKeepsWhenAnEntryEnds(t *testing.T) {
	f := newFixture(t)
	// The end of the review, which moves later.
	ends := "11:00:00"
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/calendarList"):
			_, _ = io.WriteString(w, `{"items":[{"id":"me","summary":"Work","accessRole":"owner"}]}`)
		case r.URL.Host == "www.googleapis.com":
			_, _ = fmt.Fprintf(w, `{"items":[
				{"id":"review","summary":"Review","updated":%q,"start":{"dateTime":"2027-05-04T10:00:00+02:00"},"end":{"dateTime":"2027-05-04T%s+02:00"}},
				{"id":"fair","summary":"Fair","updated":"1","start":{"date":"2027-05-06"},"end":{"date":"2027-05-08"}},
				{"id":"open","summary":"No end","updated":"1","start":{"dateTime":"2027-05-20T10:00:00Z"}}]}`, ends, ends)
		default:
			_, _ = io.WriteString(w, `{"value":[{"id":"standup","changeKey":"1","subject":"Standup","showAs":"free","start":{"dateTime":"2027-05-04T09:00:00.0000000"},"end":{"dateTime":"2027-05-04T09:15:00.0000000"}}]}`)
		}
	})
	run := int64(0)
	sync := func(id string) {
		t.Helper()
		service, _ := accounts.Find(id)
		client := &accounts.Client{Service: service, Transport: f.web, Token: func(context.Context, string) (string, error) { return "access", nil }}
		run++
		for _, source := range service.Sources {
			if source.ID == "calendar" {
				if err := f.syncSource(t.Context(), client, id, source, run); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, id := range []string{"google", "microsoft"} {
		if err := f.store.add(Connection{ID: id, Service: id, Method: App, Access: ReadOnly, Index: []string{"calendar"}, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		sync(id)
	}
	// Mail of that day is no calendar entry.
	if err := f.store.put("google", "mail", accounts.Item{ID: "m", Title: "Mail", At: time.Date(2027, 5, 4, 9, 0, 0, 0, time.UTC)}, run); err != nil {
		t.Fatal(err)
	}
	list := func(scope Scope, from, to string) []string {
		t.Helper()
		first, _ := time.Parse(time.DateOnly, from)
		last, _ := time.Parse(time.DateOnly, to)
		events, err := f.Calendar(scope)(t.Context(), first, last)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, e := range events {
			out = append(out, fmt.Sprint(e.Item, " ", e.Title, " ", e.Starts.Format("02T15:04"), " ", e.Ends.Format("02T15:04"), " ", e.WholeDay, " ", e.Free))
		}
		return out
	}
	review, standup := "me/review Review 04T08:00 04T09:00 false false", "standup Standup 04T09:00 04T09:15 false true"
	fair := "me/fair Fair 06T00:00 08T00:00 true false"
	for _, c := range []struct {
		scope    Scope
		from, to string
		want     []string
	}{
		{Scope{All: true}, "2027-05-04", "2027-05-05", []string{review, standup}},
		{Scope{Connections: []string{"microsoft"}}, "2027-05-04", "2027-05-05", []string{standup}},
		{Scope{All: true}, "2027-05-07", "2027-05-08", []string{fair}},
		// Without an end, for a trip that has none yet.
		{Scope{All: true}, "2027-05-07", "", []string{fair, "me/open No end 20T10:00 01T00:00 false false"}},
	} {
		if got := list(c.scope, c.from, c.to); !slices.Equal(got, c.want) {
			t.Errorf("%s to %s: %q", c.from, c.to, got)
		}
	}
	if f.Calendar(Scope{}) != nil {
		t.Error("a chat without connections got a calendar")
	}

	ends = "12:30:00"
	sync("google")
	if got := list(Scope{All: true}, "2027-05-04", "2027-05-05"); len(got) != 2 || !strings.Contains(got[0], "04T10:30") {
		t.Errorf("a moved end was not stored: %q", got)
	}
}
