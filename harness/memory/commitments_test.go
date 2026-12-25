package memory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func at(t *testing.T, text string) time.Time {
	t.Helper()
	out, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// diary is a calendar with these entries. It gives all of them, whatever was asked for.
func diary(entries ...Event) Calendar {
	return func(context.Context, time.Time, time.Time) ([]Event, error) { return entries, nil }
}

func saveIn(t *testing.T, f *Folder, source Source, n Note) (string, []Clash) {
	t.Helper()
	n.Type = "Commitment"
	if n.Path == "" {
		n.Body = "x"
	}
	path, clashes, err := f.Save(t.Context(), n, source)
	if err != nil {
		t.Fatal(err)
	}
	return path, clashes
}

func TestWhatClashes(t *testing.T) {
	source := said
	source.Zone = time.FixedZone("Tokyo", 9*3600)
	for _, c := range []struct {
		name          string
		first, second Note
		clash         bool
	}{
		{"another time zone, the same time", Note{Kind: "meeting", Starts: "2027-03-12T23:00:00Z"}, Note{Kind: "meeting", Starts: "2027-03-13T08:30"}, true},
		{"another time zone, only the same clock", Note{Kind: "meeting", Starts: "2027-03-12T23:00:00Z"}, Note{Kind: "meeting", Starts: "2027-03-12T23:00"}, false},
		{"a day begins in the owner's zone", Note{Kind: "event", Starts: "2027-03-13"}, Note{Kind: "meeting", Starts: "2027-03-12T15:30:00Z"}, true},
		{"and ends there", Note{Kind: "event", Starts: "2027-03-13"}, Note{Kind: "meeting", Starts: "2027-03-13T15:30:00Z"}, false},
		{"a whole day and a time in it", Note{Kind: "event", Starts: "2027-03-13"}, Note{Kind: "meeting", Starts: "2027-03-13T10:00"}, true},
		{"the same day, but free", Note{Kind: "meeting", Starts: "2027-03-13T10:00", Ends: "2027-03-13T11:00"}, Note{Kind: "meeting", Starts: "2027-03-13T11:00"}, false},
		{"away with no end yet", Note{Kind: "away", Starts: "2027-03-12"}, Note{Kind: "meeting", Starts: "2027-04-20T10:00"}, true},
		{"before being away with no end yet", Note{Kind: "away", Starts: "2027-03-12"}, Note{Kind: "meeting", Starts: "2027-03-11T10:00"}, false},
		{"two trips with no end yet", Note{Kind: "away", Starts: "2027-03-12"}, Note{Kind: "away", Starts: "2027-05-01"}, true},
		{"a meeting with no end is short", Note{Kind: "meeting", Starts: "2027-03-13T10:00"}, Note{Kind: "meeting", Starts: "2027-03-13T12:00"}, false},
		{"a deadline while away", Note{Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16"}, Note{Kind: "deadline", Ends: "2027-03-16"}, true},
		{"a deadline on the day of a meeting", Note{Kind: "meeting", Starts: "2027-03-16"}, Note{Kind: "deadline", Starts: "2027-03-16"}, false},
		{"cancelled", Note{Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16", State: "dropped"}, Note{Kind: "meeting", Starts: "2027-03-14"}, false},
		{"only an idea", Note{Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16"}, Note{Kind: "meeting", Starts: "2027-03-14", State: "idea"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The order in which Kami hears of them makes no difference.
			for _, pair := range [][2]Note{{c.first, c.second}, {c.second, c.first}} {
				f := newFolder(t)
				pair[0].Title, pair[1].Title = "One", "Two"
				one, _ := saveIn(t, f, source, pair[0])
				two, clashes := saveIn(t, f, source, pair[1])
				if len(clashes) > 1 || (len(clashes) == 1) != c.clash {
					t.Fatalf("%+v", clashes)
				}
				if c.clash && (clashes[0].A != two || clashes[0].B != one || !strings.Contains(clashes[0].Reason, "Two") || !strings.Contains(clashes[0].Reason, "One")) {
					t.Errorf("%+v", clashes)
				}
			}
		})
	}
}

func TestTheCalendarClashesToo(t *testing.T) {
	source := said
	source.Zone = time.FixedZone("Tokyo", 9*3600)
	ten := at(t, "2027-03-13T01:00:00Z") // 10:00 in Tokyo
	day := at(t, "2027-03-13T00:00:00Z")
	for _, c := range []struct {
		name  string
		entry Event
		note  Note
		clash bool
	}{
		{"at that time", Event{Title: "Dentist", Starts: ten, Ends: ten.Add(time.Hour)}, Note{Kind: "meeting", Starts: "2027-03-13T10:30"}, true},
		{"later that day", Event{Title: "Dentist", Starts: ten, Ends: ten.Add(time.Hour)}, Note{Kind: "meeting", Starts: "2027-03-13T11:00"}, false},
		{"during a trip", Event{Title: "Dentist", Starts: ten, Ends: ten.Add(time.Hour)}, Note{Kind: "away", Starts: "2027-03-12", Ends: "2027-03-14"}, true},
		{"without an end", Event{Title: "Dentist", Starts: ten}, Note{Kind: "meeting", Starts: "2027-03-13T10:30"}, true},
		{"a whole day is one of the owner", Event{Title: "Fair", Starts: day, Ends: day.AddDate(0, 0, 1), WholeDay: true}, Note{Kind: "meeting", Starts: "2027-03-13T08:00"}, true},
		{"and not of UTC", Event{Title: "Fair", Starts: day, Ends: day.AddDate(0, 0, 1), WholeDay: true}, Note{Kind: "meeting", Starts: "2027-03-14T08:00"}, false},
		{"it takes no time", Event{Title: "Ana's birthday", Starts: day, WholeDay: true, Free: true}, Note{Kind: "meeting", Starts: "2027-03-13T08:00"}, false},
		{"a deadline needs nobody", Event{Title: "Dentist", Starts: ten}, Note{Kind: "deadline", Starts: "2027-03-13"}, false},
		{"it is the same meeting", Event{Title: "client ", Starts: ten}, Note{Kind: "meeting", Starts: "2027-03-13T10:00"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFolder(t)
			c.entry.Item, c.note.Title = "work/e1", "Client"
			source.Calendar = diary(c.entry)
			path, clashes := saveIn(t, f, source, c.note)
			if len(clashes) > 1 || (len(clashes) == 1) != c.clash {
				t.Fatalf("%+v", clashes)
			}
			if c.clash && (clashes[0].A != path || clashes[0].B != "calendar:work/e1") {
				t.Errorf("%+v", clashes)
			}
		})
	}
}

func TestOverlappingListsNotesAndTheCalendar(t *testing.T) {
	f := newFolder(t)
	source := said
	source.Zone = time.FixedZone("Tokyo", 9*3600)
	trip, _ := saveIn(t, f, source, Note{Title: "Lisbon", Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16"})
	saveIn(t, f, source, Note{Title: "Porto", Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16", State: "dropped"})
	saveIn(t, f, source, Note{Title: "Later", Kind: "meeting", Starts: "2027-03-20"})
	from := time.Date(2027, 3, 13, 0, 0, 0, 0, source.Zone)
	calendar := diary(
		Event{Item: "a", Title: "Ana's birthday", Starts: at(t, "2027-03-13T00:00:00Z"), WholeDay: true, Free: true},
		Event{Item: "b", Title: "Dentist", Starts: at(t, "2027-03-13T01:00:00Z")},
		Event{Item: "c", Title: "Next day", Starts: at(t, "2027-03-13T15:00:00Z")},
		Event{Item: "d", Title: "Lisbon", Starts: at(t, "2027-03-12T00:00:00Z"), Ends: at(t, "2027-03-17T00:00:00Z"), WholeDay: true},
	)
	found, err := f.Overlapping(t.Context(), calendar, from, from.AddDate(0, 0, 1))
	paths := []string{}
	for _, each := range found {
		paths = append(paths, each.Path)
	}
	if err != nil || !slices.Equal(paths, []string{trip, "calendar:a", "calendar:b"}) {
		t.Errorf("%v %v", paths, err)
	}

	broken := errors.New("the calendar cannot be read")
	found, err = f.Overlapping(t.Context(), func(context.Context, time.Time, time.Time) ([]Event, error) { return nil, broken }, from, from.AddDate(0, 0, 1))
	if !errors.Is(err, broken) || len(found) != 1 || found[0].Path != trip {
		t.Errorf("%+v %v", found, err)
	}
}

func TestAClashIsRaisedOncePerPairAndDate(t *testing.T) {
	f := newFolder(t)
	f.State = filepath.Join(t.TempDir(), "storages", "clashes.json")
	dentist := Event{Item: "work/e1", Title: "Dentist", Starts: at(t, "2027-03-14T10:00:00Z"), Ends: at(t, "2027-03-14T11:00:00Z")}
	source := said
	source.Zone, source.Calendar = time.UTC, diary(dentist)
	raised := func(n Note, want ...string) string {
		t.Helper()
		path, clashes := saveIn(t, f, source, n)
		got := []string{}
		for _, clash := range clashes {
			got = append(got, clash.B)
		}
		if !slices.Equal(got, append([]string{}, want...)) {
			t.Errorf("%+v: %v, want %v", n, got, want)
		}
		return path
	}
	trip := raised(Note{Title: "Lisbon", Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16"}, "calendar:work/e1")
	client := raised(Note{Title: "Client", Kind: "meeting", Starts: "2027-03-15"}, trip)
	raised(Note{Path: trip, Add: "Hotel Avenida."})
	raised(Note{Path: client, Add: "Bring the offer."})

	// The Host starts again.
	state := f.State
	f = NewFolder(f.Root())
	f.State = state
	raised(Note{Path: trip, Add: "Flight TP1022."})

	// Without the calendar nothing is known about it, so nothing is forgotten either.
	source.Calendar = nil
	raised(Note{Path: trip, Add: "Seat 4A."})
	source.Calendar = diary(dentist)
	raised(Note{Path: trip, Add: "Gate 7."})

	raised(Note{Path: client, Starts: "2027-03-13"}, trip) // One date moved.
	raised(Note{Path: client, Starts: "2027-04-13"})       // It fits now,
	raised(Note{Path: client, Starts: "2027-03-13"}, trip) // and no longer.

	dentist.Starts, dentist.Ends = dentist.Starts.Add(time.Hour), dentist.Ends.Add(time.Hour)
	source.Calendar = diary(dentist)
	raised(Note{Path: trip, Add: "Gate 8."}, "calendar:work/e1") // The calendar moved.

	// A new path is still the same trip.
	if err := f.Move(t.Context(), trip, "topics/travel/lisbon.md"); err != nil {
		t.Fatal(err)
	}
	raised(Note{Path: "topics/travel/lisbon.md", Add: "Gate 9."})
	raised(Note{Path: "topics/travel/lisbon.md", State: "dropped"})
	raised(Note{Path: "topics/travel/lisbon.md", State: "active"}, client, "calendar:work/e1")

	if _, err := f.Forget(t.Context(), "topics/travel/lisbon.md", nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(state)
	if err != nil || strings.Contains(string(data), "lisbon") {
		t.Errorf("%s %v", data, err)
	}
}

func TestTimesWithoutAZoneAreTheOwners(t *testing.T) {
	f := newFolder(t)
	f.State = filepath.Join(t.TempDir(), "clashes.json")
	source := said
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	source.Zone = tokyo
	saveIn(t, f, source, Note{Title: "Early", Kind: "meeting", Starts: "2027-01-01T09:00"})

	// The background Agent has no browser that tells it where the owner is.
	state := f.State
	f = NewFolder(f.Root())
	f.State = state
	source.Zone = nil
	source.Calendar = diary(Event{Item: "e", Title: "Dentist", Starts: at(t, "2027-03-13T01:00:00Z")})
	if _, clashes := saveIn(t, f, source, Note{Title: "Client", Kind: "meeting", Starts: "2027-03-13T10:00"}); len(clashes) != 1 {
		t.Errorf("%+v", clashes)
	}
}

func TestACalendarThatFailsDoesNotUndoTheNote(t *testing.T) {
	f := newFolder(t)
	trip := save(t, f, Note{Type: "Commitment", Title: "Lisbon", Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16", Body: "x"})
	source := said
	source.Calendar = func(context.Context, time.Time, time.Time) ([]Event, error) { return nil, errors.New("broken") }
	path, clashes := saveIn(t, f, source, Note{Title: "Client", Kind: "meeting", Starts: "2027-03-13"})
	if len(clashes) != 1 || clashes[0].B != trip {
		t.Errorf("%+v", clashes)
	}
	if _, err := f.Read(path); err != nil {
		t.Error(err)
	}
}
