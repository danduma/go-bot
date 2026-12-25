//go:build sim

package asof

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

type calendar struct {
	id   string
	body map[string]any
	zone *time.Location
}

// event is a calendar entry with the versions of it that are known: those in
// the saved copies, and those that came by mail as invitations.
type event struct {
	calendar  *calendar
	id, uid   string
	master    string // of a single date that was changed in a series
	created   int64
	versions  []version // oldest first
	instances []instance
	single    map[string]*event // those dates of a series that are entries of their own
}

type version struct {
	from    int64
	body    map[string]any
	deleted bool
	// number and said tell which of two versions is newer: how often the entry
	// had been changed in an important way, and when this was written.
	number  int
	said    int64
	invited bool // It came by mail.
}

// instance is one date of a series, as Google worked it out from the version
// that was there when the archive was made.
type instance struct {
	id      string
	updated int64
	body    map[string]any
	deleted bool
}

// How an entry can be seen at a moment.
type sight int

const (
	absent       sight = iota // it was not there yet, or no longer
	hidden                    // it was there, but only a later version is known
	shown                     // as it was
	deletedLater              // as it was when it was deleted
)

func text(body map[string]any, name string) string { s, _ := body[name].(string); return s }

func stamp(s string) int64 {
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return at.UnixMilli()
}

// when reads a start or an end. A whole day begins at midnight in the calendar.
func when(body map[string]any, name string, zone *time.Location) (at time.Time, wholeDay bool) {
	value, _ := body[name].(map[string]any)
	if day := text(value, "date"); day != "" {
		at, _ = time.ParseInLocation(time.DateOnly, day, zone)
		return at, true
	}
	at, _ = time.Parse(time.RFC3339, text(value, "dateTime"))
	return at, false
}

func (a *archive) readCalendars() error {
	byID := map[string]*calendar{}
	err := a.rows("SELECT id, body FROM calendars ORDER BY id", func(scan func(...any) error) error {
		var c calendar
		var raw string
		if err := scan(&c.id, &raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &c.body); err != nil {
			return err
		}
		zone, err := time.LoadLocation(text(c.body, "timeZone"))
		if err != nil {
			zone = time.UTC
		}
		c.zone = zone
		a.calendars = append(a.calendars, c)
		return nil
	})
	if err != nil {
		return err
	}
	for i := range a.calendars {
		byID[a.calendars[i].id] = &a.calendars[i]
	}
	events := map[[2]string]*event{}
	err = a.rows("SELECT calendar, id, body FROM events ORDER BY calendar, id, updated", func(scan func(...any) error) error {
		var in, id, raw string
		if err := scan(&in, &id, &raw); err != nil {
			return err
		}
		v := version{}
		if err := json.Unmarshal([]byte(raw), &v.body); err != nil {
			return err
		}
		c := byID[in]
		if c == nil || stamp(text(v.body, "created")) == 0 {
			return nil // Of an entry deleted long ago Google returns only the id.
		}
		e := events[[2]string{in, id}]
		if e == nil {
			e = &event{calendar: c, id: id, uid: text(v.body, "iCalUID"), master: text(v.body, "recurringEventId"), created: stamp(text(v.body, "created"))}
			events[[2]string{in, id}] = e
			a.events = append(a.events, e)
		}
		v.from, v.deleted = max(stamp(text(v.body, "updated")), e.created), text(v.body, "status") == "cancelled"
		number, _ := v.body["sequence"].(float64)
		v.number, v.said = int(number), stamp(text(v.body, "updated"))
		e.versions = append(e.versions, v)
		return nil
	})
	if err != nil {
		return err
	}
	if err := a.readInvitations(); err != nil {
		return err
	}
	for key, e := range events {
		if series := events[[2]string{key[0], e.master}]; series != nil {
			if series.single == nil {
				series.single = map[string]*event{}
			}
			series.single[e.id] = e
		}
	}
	return a.rows("SELECT calendar, body FROM instances ORDER BY calendar, id", func(scan func(...any) error) error {
		var in, raw string
		if err := scan(&in, &raw); err != nil {
			return err
		}
		i := instance{}
		if err := json.Unmarshal([]byte(raw), &i.body); err != nil {
			return err
		}
		i.id, i.updated, i.deleted = text(i.body, "id"), stamp(text(i.body, "updated")), text(i.body, "status") == "cancelled"
		if e := events[[2]string{in, text(i.body, "recurringEventId")}]; e != nil {
			e.instances = append(e.instances, i)
		}
		return nil
	})
}

// readInvitations adds what the mail says about entries. An invitation tells
// how an entry was when the mail came, also if it was changed later.
func (a *archive) readInvitations() error {
	byUID := map[string][]*event{}
	for _, e := range a.events {
		byUID[e.uid] = append(byUID[e.uid], e)
	}
	err := a.rows("SELECT mail, body FROM invitations ORDER BY mail", func(scan func(...any) error) error {
		var id, raw string
		if err := scan(&id, &raw); err != nil {
			return err
		}
		m := a.byID[id]
		if m == nil {
			return nil
		}
		for _, invited := range readICS(raw) {
			for _, e := range byUID[invited.uid] {
				if !invited.about(e) {
					continue // It is about another date of the series.
				}
				e.versions = append(e.versions, invited.version(e, m.arrived))
			}
		}
		return nil
	})
	for _, e := range a.events {
		slices.SortStableFunc(e.versions, func(x, y version) int { return cmp.Compare(x.from, y.from) })
		e.dropOld()
	}
	return err
}

// dropOld takes away the invitations that tell nothing new: one can come late,
// be overtaken by a newer one or be sent again. After the last saved version
// nothing has changed, or Google would have a later one.
func (e *event) dropOld() {
	last := int64(0)
	for _, v := range e.versions {
		if !v.invited {
			last = v.from
		}
	}
	var known version
	e.versions = slices.DeleteFunc(e.versions, func(v version) bool {
		if v.invited && (v.from >= last || known.body != nil && cmp.Or(cmp.Compare(v.number, known.number), cmp.Compare(v.said, known.said)) <= 0) {
			return true
		}
		known = v
		return false
	})
}

// at returns the entry as it was, or why it cannot be shown.
func (e *event) at(now int64) (version, sight) {
	if now < e.created {
		return version{}, absent
	}
	var last version
	for _, v := range e.versions {
		if v.from <= now {
			last = v
		}
	}
	switch {
	case last.deleted:
		return last, absent
	case last.body != nil:
		return last, shown
	}
	// A deleted entry is as it was at the end of its life.
	if first := e.versions[0]; first.deleted && text(first.body, "summary") != "" && first.body["start"] != nil {
		body := maps.Clone(first.body)
		body["status"], body["updated"] = "confirmed", text(body, "created")
		delete(body, "etag")
		return version{from: e.created, body: body}, deletedLater
	}
	return version{}, hidden
}

func (e *event) series(v version) bool { return v.body["recurrence"] != nil }

// datesUnknown says that a series is known as it was, but not on which days it
// fell: Google tells those only of its newest version, which has another rhythm.
func (e *event) datesUnknown(v version) bool {
	newest := e.versions[len(e.versions)-1]
	return (e.series(v) || e.series(newest)) && !sameRhythm(v.body, newest.body)
}

// dates returns the single dates of a series at a time. One that was moved or
// deleted later is where the series puts it.
func (e *event) dates(now int64) (out []version) {
	v, seen := e.at(now)
	if seen == absent {
		return nil
	}
	// The dates are those of the newest version, so an older one with another
	// rhythm cannot use them.
	usable := seen != hidden && !e.datesUnknown(v)
	for _, i := range e.instances {
		if i.updated <= now {
			out = append(out, version{from: i.updated, body: i.body, deleted: i.deleted})
			continue
		}
		if own := e.single[i.id]; own != nil { // An invitation can tell where it was before.
			if known, seen := own.at(now); seen == shown || known.deleted {
				out = append(out, known)
				continue
			}
		}
		original, ok := i.body["originalStartTime"].(map[string]any)
		if !usable || !ok {
			continue
		}
		body := maps.Clone(v.body)
		delete(body, "recurrence")
		delete(body, "etag")
		body["id"], body["recurringEventId"], body["originalStartTime"], body["start"] = i.id, e.id, original, original
		from, whole := when(v.body, "start", e.calendar.zone)
		to, _ := when(v.body, "end", e.calendar.zone)
		start, _ := when(body, "start", e.calendar.zone)
		end := maps.Clone(original)
		if whole {
			end["date"] = start.AddDate(0, 0, int(to.Sub(from).Hours()+12)/24).Format(time.DateOnly)
		} else {
			end["dateTime"] = start.Add(to.Sub(from)).Format(time.RFC3339)
		}
		body["end"] = end
		out = append(out, version{from: v.from, body: body})
	}
	return out
}

func sameRhythm(x, y map[string]any) bool {
	rule := func(body map[string]any) string {
		out := []string{}
		lines, _ := body["recurrence"].([]any)
		for _, line := range lines {
			line, _ := line.(string)
			if name, parts, found := strings.Cut(line, ":"); found && name == "RRULE" {
				list := strings.Split(parts, ";")
				slices.Sort(list)
				out = append(out, strings.Join(list, ";"))
			} else {
				out = append(out, line)
			}
		}
		slices.Sort(out)
		start, _ := when(body, "start", time.UTC)
		return strings.Join(out, "\n") + start.UTC().String()
	}
	return rule(x) == rule(y)
}

// ---- answering

func (g *Gate) findCalendar(id string) *calendar {
	for i := range g.archive.calendars {
		if c := &g.archive.calendars[i]; c.id == id || id == "primary" && c.body["primary"] == true {
			return c
		}
	}
	return nil
}

func (g *Gate) calendar(q *question) (any, error) {
	switch path := q.path; {
	case len(path) == 3 && path[0] == "users" && path[2] == "calendarList":
		if err := g.knows(q, "maxResults", "minAccessRole", "showDeleted", "showHidden", "pageToken"); err != nil {
			return nil, err
		}
		items := []any{}
		for _, c := range g.archive.calendars {
			if c.body["hidden"] != true || q.yes("showHidden") {
				items = append(items, c.body)
			}
		}
		return map[string]any{"kind": "calendar#calendarList", "items": items}, nil
	case len(path) == 4 && path[0] == "users" && path[2] == "calendarList", len(path) == 2 && path[0] == "calendars":
		c := g.findCalendar(path[len(path)-1])
		if c == nil {
			return nil, errMissing
		}
		return c.body, nil
	case len(path) >= 3 && path[0] == "calendars" && path[2] == "events":
		c := g.findCalendar(path[1])
		switch {
		case c == nil:
			return nil, errMissing
		case len(path) == 3:
			return g.listEvents(q, c, "")
		case len(path) == 4:
			return g.oneEvent(q, c, path[3])
		case len(path) == 5 && path[4] == "instances":
			return g.listEvents(q, c, path[3])
		}
	}
	return nil, g.unavailable(q, "the saved copy does not have it", errScope)
}

func (g *Gate) oneEvent(q *question, c *calendar, id string) (any, error) {
	if err := g.knows(q, "timeZone", "maxAttendees", "alwaysIncludeEmail"); err != nil {
		return nil, err
	}
	for _, e := range g.archive.events {
		if e.calendar != c || e.id != id && !strings.HasPrefix(id, e.id+"_") {
			continue
		}
		v, seen := e.at(q.now)
		if e.id == id && (seen == shown || seen == deletedLater) {
			return v.body, nil
		}
		if e.id == id && seen == hidden {
			return nil, g.unavailable(q, "only a later version of this entry is known", errMissing)
		}
		if e.id != id {
			for _, date := range e.dates(q.now) {
				if text(date.body, "id") == id && !date.deleted {
					return date.body, nil
				}
			}
		}
	}
	return nil, errMissing
}

// entries lists what a calendar showed, with each date of a series by itself
// or each series once.
func (g *Gate) entries(c *calendar, now int64, single bool) (out []version) {
	masters := map[string]bool{}
	for _, e := range g.archive.events {
		if e.calendar == c && e.master == "" {
			masters[e.id] = true
		}
	}
	for _, e := range g.archive.events {
		if e.calendar != c {
			continue
		}
		v, seen := e.at(now)
		if single {
			if e.master != "" && masters[e.master] {
				continue // It is among the dates of its series.
			}
			if newest := e.versions[len(e.versions)-1]; e.series(newest) || len(e.instances) > 0 {
				out = append(out, e.dates(now)...)
				continue
			}
		}
		if seen == shown || seen == deletedLater {
			out = append(out, v)
		} else if last := v; seen == absent && last.body != nil {
			out = append(out, last) // Deleted, for those who ask for it.
		}
	}
	return out
}

func (g *Gate) listEvents(q *question, c *calendar, series string) (any, error) {
	if err := g.knows(q, "singleEvents", "timeMin", "timeMax", "q", "maxResults", "pageToken", "orderBy", "showDeleted", "updatedMin", "iCalUID", "timeZone", "maxAttendees", "alwaysIncludeEmail", "showHiddenInvitations", "syncToken", "originalStart"); err != nil {
		return nil, err
	}
	if q.query.Get("syncToken") != "" {
		return nil, &refusal{status: 410, message: "Sync token is no longer valid, a full sync is required."}
	}
	limits := map[string]time.Time{}
	for _, name := range []string{"timeMin", "timeMax", "updatedMin"} {
		if value := q.query.Get(name); value != "" {
			at, err := time.Parse(time.RFC3339, value)
			if err != nil {
				return nil, invalid("Bad Request: " + name)
			}
			limits[name] = at
		}
	}
	size, err := q.number("maxResults", 250, 2500)
	if err != nil {
		return nil, err
	}
	single := q.yes("singleEvents") || series != ""
	order := q.query.Get("orderBy")
	if order == "startTime" && !single {
		return nil, invalid("The requested ordering is not available for the particular query.")
	}
	words := strings.Fields(strings.ToLower(strings.ReplaceAll(q.query.Get("q"), `"`, " ")))
	found := []version{}
	for _, v := range g.entries(c, q.now, single) {
		start, _ := when(v.body, "start", c.zone)
		end, _ := when(v.body, "end", c.zone)
		repeats := v.body["recurrence"] != nil
		switch from, to, since := limits["timeMin"], limits["timeMax"], limits["updatedMin"]; {
		case v.deleted && !q.yes("showDeleted"),
			series != "" && text(v.body, "recurringEventId") != series,
			!from.IsZero() && !end.After(from) && !repeats,
			!to.IsZero() && !start.Before(to),
			!since.IsZero() && v.from < since.UnixMilli(),
			q.query.Get("iCalUID") != "" && text(v.body, "iCalUID") != q.query.Get("iCalUID"),
			!holds(v.body, words):
			continue
		}
		found = append(found, v)
	}
	slices.SortStableFunc(found, func(x, y version) int {
		if order == "updated" {
			return cmp.Or(cmp.Compare(x.from, y.from), strings.Compare(text(x.body, "id"), text(y.body, "id")))
		}
		a, _ := when(x.body, "start", c.zone)
		b, _ := when(y.body, "start", c.zone)
		return cmp.Or(a.Compare(b), strings.Compare(text(x.body, "id"), text(y.body, "id")))
	})
	start := 0
	if token := q.query.Get("pageToken"); token != "" {
		if start, err = strconv.Atoi(token); err != nil || start < 0 || start > len(found) {
			return nil, invalid("Invalid page token value.")
		}
	}
	out := map[string]any{"kind": "calendar#events", "summary": c.body["summary"], "timeZone": c.body["timeZone"], "accessRole": c.body["accessRole"]}
	items := []any{}
	for _, v := range found[start:min(start+size, len(found))] {
		items = append(items, v.body)
	}
	if start+size < len(found) {
		out["nextPageToken"] = strconv.Itoa(start + size)
	}
	out["items"] = items
	return out, nil
}

// holds looks for words where Google's calendar search does.
func holds(body map[string]any, words []string) bool {
	if len(words) == 0 {
		return true
	}
	all := []string{text(body, "summary"), text(body, "description"), text(body, "location")}
	people, _ := body["attendees"].([]any)
	for _, each := range append(people, body["organizer"], body["creator"]) {
		person, _ := each.(map[string]any)
		all = append(all, text(person, "displayName"), text(person, "email"))
	}
	where := strings.ToLower(strings.Join(all, "\n"))
	return !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(where, word) })
}

// freeBusy is a question although Google wants it as a POST. It is answered
// here, so Google still gets nothing but GET.
func (g *Gate) freeBusy(q *question) (any, error) {
	var in struct {
		TimeMin, TimeMax time.Time
		Items            []struct{ ID string }
	}
	if json.Unmarshal(q.body, &in) != nil || in.TimeMin.IsZero() || in.TimeMax.IsZero() {
		return nil, invalid("Bad Request")
	}
	calendars := map[string]any{}
	for _, item := range in.Items {
		c := g.findCalendar(item.ID)
		if c == nil {
			calendars[item.ID] = map[string]any{"errors": []any{map[string]string{"domain": "global", "reason": "notFound"}}, "busy": []any{}}
			continue
		}
		type span struct{ from, to time.Time }
		spans := []span{}
		for _, v := range g.entries(c, q.now, true) {
			start, _ := when(v.body, "start", c.zone)
			end, _ := when(v.body, "end", c.zone)
			if v.deleted || text(v.body, "transparency") == "transparent" || declined(v.body) || !end.After(in.TimeMin) || !start.Before(in.TimeMax) {
				continue
			}
			spans = append(spans, span{start, end})
		}
		slices.SortFunc(spans, func(x, y span) int { return x.from.Compare(y.from) })
		busy := []any{}
		for i := 0; i < len(spans); {
			whole := spans[i]
			for i++; i < len(spans) && !spans[i].from.After(whole.to); i++ {
				if spans[i].to.After(whole.to) {
					whole.to = spans[i].to
				}
			}
			busy = append(busy, map[string]string{"start": whole.from.UTC().Format(time.RFC3339), "end": whole.to.UTC().Format(time.RFC3339)})
		}
		calendars[item.ID] = map[string]any{"busy": busy}
	}
	return map[string]any{"kind": "calendar#freeBusy", "timeMin": in.TimeMin.UTC().Format(time.RFC3339), "timeMax": in.TimeMax.UTC().Format(time.RFC3339), "calendars": calendars}, nil
}

func declined(body map[string]any) bool {
	people, _ := body["attendees"].([]any)
	return slices.ContainsFunc(people, func(each any) bool {
		person, _ := each.(map[string]any)
		return person["self"] == true && text(person, "responseStatus") == "declined"
	})
}
