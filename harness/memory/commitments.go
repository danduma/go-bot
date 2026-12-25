package memory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// Clash is two things on one date that do not go together: note paths, or "calendar:<item>".
type Clash struct {
	A      string `json:"a"`
	B      string `json:"b"`
	Reason string `json:"reason"`
}

// Event is an entry of the owner's calendar.
type Event struct {
	Item, Title string
	// Starts and Ends are times. Of a whole day only the date counts, whatever the
	// zone, and Ends is the day after the last. Ends is zero if it is not known.
	Starts, Ends time.Time
	WholeDay     bool
	// Free entries, such as birthdays, take none of the owner's time.
	Free bool
}

// Calendar lists what may be on between two times. It can give more than that. A zero
// end asks for everything from the start on.
type Calendar func(ctx context.Context, from, to time.Time) ([]Event, error)

const calendarPrefix = "calendar:"

// Dated is a commitment or a calendar entry with its time.
type Dated struct {
	Path  string // of the note, or "calendar:<item>"
	Title string
	Kind  string
	Free  bool
	From  time.Time
	// To is the first moment after it, or zero as long as no end is known.
	To    time.Time
	Dates string // for people

	written string // the dates as they are stored, to notice a change
}

// parseTime reads a date or a time of a note. A date stands for the whole day. What
// names no zone is meant in the given one.
func parseTime(text string, zone *time.Location) (at time.Time, day bool, err error) {
	if at, err = time.ParseInLocation(time.DateOnly, text, zone); err == nil {
		return at, true, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if at, err = time.ParseInLocation(layout, text, zone); err == nil {
			return at, false, nil
		}
	}
	return at, false, fmt.Errorf("%q is not a date such as 2027-03-12 or a time such as 2027-03-12T10:00", text)
}

// span is when a commitment takes place, up to but without its end. Being away goes on
// until an end is known, and then to is zero. Anything else without an end lasts for its
// day or for an hour.
func (n Note) span(zone *time.Location) (from, to time.Time, err error) {
	starts := cmp.Or(n.Starts, n.Ends) // A deadline may have only an end.
	from, day, err := parseTime(starts, zone)
	if err != nil {
		return from, to, err
	}
	if n.Ends == "" {
		switch {
		case n.Kind == "away":
			return from, time.Time{}, nil
		case day:
			return from, from.AddDate(0, 0, 1), nil
		}
		return from, from.Add(time.Hour), nil
	}
	if to, day, err = parseTime(n.Ends, zone); err != nil {
		return from, to, err
	}
	if to.Before(from) {
		return from, to, fmt.Errorf("it ends on %s, before it starts on %s", n.Ends, starts)
	}
	if day {
		to = to.AddDate(0, 0, 1)
	}
	return from, to, nil
}

func (n Note) dates() string {
	if n.Ends == "" || n.Ends == n.Starts {
		return n.Starts
	}
	return strings.TrimPrefix(n.Starts+" to "+n.Ends, " to ")
}

// binding commitments still hold: they are no mere idea, and neither done nor cancelled.
func (n Note) binding() bool {
	return isCommitment(n) && (n.Starts != "" || n.Ends != "") && !slices.Contains([]string{"idea", "done", "dropped"}, n.State)
}

func (n Note) dated(zone *time.Location) (Dated, error) {
	from, to, err := n.span(zone)
	out := Dated{Path: n.Path, Title: n.Title, Kind: n.Kind, From: from, To: to, Dates: n.dates(), written: n.Starts + "/" + n.Ends}
	if to.IsZero() {
		out.Dates += ", with no end yet"
	}
	return out, err
}

func (e Event) dated(zone *time.Location) Dated {
	out := Dated{Path: calendarPrefix + e.Item, Title: e.Title, Kind: "event", Free: e.Free, From: e.Starts.In(zone), To: e.Ends.In(zone),
		written: e.Starts.UTC().Format(time.RFC3339) + "/" + e.Ends.UTC().Format(time.RFC3339)}
	if !e.WholeDay {
		if e.Ends.IsZero() {
			out.To = out.From.Add(time.Hour)
		}
		out.Dates = out.From.Format("2006-01-02T15:04") + " to " + out.To.Format("2006-01-02T15:04")
		return out
	}
	midnight := func(at time.Time) time.Time {
		year, month, day := at.UTC().Date()
		return time.Date(year, month, day, 0, 0, 0, 0, zone)
	}
	out.From, out.To = midnight(e.Starts), midnight(e.Ends)
	if !out.To.After(out.From) {
		out.To = out.From.AddDate(0, 0, 1)
	}
	out.Dates = out.From.Format(time.DateOnly)
	if last := out.To.AddDate(0, 0, -1).Format(time.DateOnly); last != out.Dates {
		out.Dates += " to " + last
	}
	return out
}

// overlaps reports whether it is on at some moment between two times. A zero end is open.
func (d Dated) overlaps(from, to time.Time) bool {
	return d.From.Equal(from) || (to.IsZero() || d.From.Before(to)) && (d.To.IsZero() || from.Before(d.To))
}

// clashes reports whether the owner cannot do both. A deadline needs nobody at a
// certain hour, so it only clashes with being away.
func (d Dated) clashes(other Dated) bool {
	if d.Free || other.Free || (d.Kind == "deadline" || other.Kind == "deadline") && d.Kind != "away" && other.Kind != "away" {
		return false
	}
	return d.overlaps(other.From, other.To)
}

// Overlapping lists the commitments that hold, and the calendar entries, that are on
// between two times. The zone of from is the owner's. A calendar entry with the title
// and time of a commitment is the same thing, so only the note is listed. What can be
// read is listed even with an error.
func (f *Folder) Overlapping(ctx context.Context, calendar Calendar, from, to time.Time) ([]Dated, error) {
	notes, err := f.Notes()
	if len(notes) == 0 && err != nil {
		return nil, err
	}
	found, calendarErr := overlapping(ctx, notes, calendar, from, to)
	return found, errors.Join(err, calendarErr)
}

func overlapping(ctx context.Context, notes []Note, calendar Calendar, from, to time.Time) ([]Dated, error) {
	var out []Dated
	for _, n := range notes {
		if !n.binding() {
			continue
		}
		// Dates that somebody wrote in another way cannot be compared.
		if each, err := n.dated(from.Location()); err == nil && each.overlaps(from, to) {
			out = append(out, each)
		}
	}
	if calendar == nil {
		return out, nil
	}
	events, err := calendar(ctx, from, to)
	if err != nil {
		return out, fmt.Errorf("read the calendar: %w", err)
	}
	commitments := out
	for _, e := range events {
		each := e.dated(from.Location())
		if each.overlaps(from, to) && !slices.ContainsFunc(commitments, func(note Dated) bool {
			return strings.EqualFold(strings.TrimSpace(note.Title), strings.TrimSpace(each.Title)) && note.overlaps(each.From, each.To)
		}) {
			out = append(out, each)
		}
	}
	return out, nil
}

// newClashes finds what else is on the dates of a note that was just saved, and tells
// of each pair once for the same dates. The error is only about the calendar.
func (f *Folder) newClashes(ctx context.Context, n Note, notes []Note, calendar Calendar, zone *time.Location) ([]Clash, error) {
	var found []raised
	var clashes []Clash
	var calendarErr error
	seenCalendar := map[string]bool{}
	if n.binding() {
		self, err := n.dated(zone)
		if err != nil {
			return nil, nil // Written by hand; Save checks the dates it is given.
		}
		var others []Dated
		// A time that names its zone keeps it, and the other notes are meant in the owner's.
		others, calendarErr = overlapping(ctx, notes, calendar, self.From.In(zone), self.To)
		for _, other := range others {
			if strings.HasPrefix(other.Path, calendarPrefix) {
				seenCalendar[other.Path] = true
			}
			if other.Path != n.Path && self.clashes(other) {
				found = append(found, raised{n.Path, self.written, other.Path, other.written})
				clashes = append(clashes, Clash{A: n.Path, B: other.Path, Reason: fmt.Sprintf("%s (%s) is at the same time as %s (%s)", self.Title, self.Dates, other.Title, other.Dates)})
			}
		}
	}
	var old []raised
	err := f.changeState(func(s *state) {
		old = s.Raised
		var next []raised
		for _, each := range old {
			about := each.A == n.Path || each.B == n.Path
			withCalendar := strings.HasPrefix(each.A, calendarPrefix) || strings.HasPrefix(each.B, calendarPrefix)
			// What no longer clashes is told again if it comes back.
			// An unseen event may belong to a connection this chat cannot read.
			if !about || n.binding() && withCalendar && !seenCalendar[each.A] && !seenCalendar[each.B] {
				next = append(next, each)
			}
		}
		s.Raised = append(next, found...)
	})
	var fresh []Clash
	for i, each := range found {
		if !slices.ContainsFunc(old, each.same) {
			fresh = append(fresh, clashes[i])
		}
	}
	return fresh, errors.Join(calendarErr, err)
}

func startDay(n Note, today string) string {
	if at, _, err := parseTime(cmp.Or(n.Starts, n.Ends), time.Local); err == nil {
		return at.Format(time.DateOnly)
	}
	return today
}

func isCommitment(n Note) bool {
	return n.Type == "Commitment" || path.Dir(n.Path) == "commitments"
}
