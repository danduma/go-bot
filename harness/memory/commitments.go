package memory

import (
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

// parseTime reads a date or a time of a note. A date stands for the whole day.
func parseTime(text string) (at time.Time, day bool, err error) {
	if at, err = time.ParseInLocation(time.DateOnly, text, time.Local); err == nil {
		return at, true, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if at, err = time.ParseInLocation(layout, text, time.Local); err == nil {
			return at, false, nil
		}
	}
	return at, false, fmt.Errorf("%q is not a date such as 2027-03-12 or a time such as 2027-03-12T10:00", text)
}

// span is when a commitment takes place, up to but without its end.
func (n Note) span() (from, to time.Time, err error) {
	from, day, err := parseTime(n.Starts)
	if err != nil {
		return from, to, err
	}
	to = from.Add(time.Hour)
	if day {
		to = from.AddDate(0, 0, 1)
	}
	if n.Ends != "" {
		if to, day, err = parseTime(n.Ends); err != nil {
			return from, to, err
		}
		if to.Before(from) {
			return from, to, fmt.Errorf("it ends on %s, before it starts on %s", n.Ends, n.Starts)
		}
		if day {
			to = to.AddDate(0, 0, 1)
		}
	}
	return from, to, nil
}

func (n Note) dates() string {
	if n.Ends == "" || n.Ends == n.Starts {
		return n.Starts
	}
	return strings.TrimPrefix(n.Starts+" to "+n.Ends, " to ")
}

func (n Note) binding() bool {
	return n.Starts != "" && !slices.Contains([]string{"idea", "done", "dropped"}, n.State)
}

// clashesOf finds what else is on the dates of a note. Two things clash when both need
// the person, and a deadline clashes with being away.
func clashesOf(n Note, others []Note) []Clash {
	from, to, err := n.span()
	if err != nil || !n.binding() {
		return nil
	}
	var out []Clash
	for _, other := range others {
		if other.Path == n.Path || !other.binding() || (n.Kind == "deadline" || other.Kind == "deadline") && n.Kind != "away" && other.Kind != "away" {
			continue
		}
		otherFrom, otherTo, err := other.span()
		if err != nil || !from.Before(otherTo) || !otherFrom.Before(to) {
			continue
		}
		out = append(out, Clash{A: n.Path, B: other.Path, Reason: fmt.Sprintf("%s (%s) is at the same time as %s (%s)", n.Title, n.dates(), other.Title, other.dates())})
	}
	return out
}

func startDay(n Note, today string) string {
	if at, _, err := parseTime(n.Starts); err == nil {
		return at.Format(time.DateOnly)
	}
	return today
}

func isCommitment(n Note) bool {
	return n.Type == "Commitment" || path.Dir(n.Path) == "commitments"
}
