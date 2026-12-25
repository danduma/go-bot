//go:build sim

package asof

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"kami/internal/connectors/asof/asoftest"
)

// entry is an event as Google returns it. more overrides what it would be.
func entry(id string, created, updated, start time.Time, more ...string) string {
	form := func(at time.Time) string { return at.Format(time.RFC3339) }
	return fmt.Sprintf(`{"kind":"calendar#event","id":%q,"iCalUID":"%s@google.com","status":"confirmed","summary":%q,"etag":"x","created":%q,"updated":%q,"start":{"dateTime":%q},"end":{"dateTime":%q}`,
		id, id, id, form(created), form(updated), form(start), form(start.Add(time.Hour))) + strings.Join(append([]string{""}, more...), ",") + "}"
}

func (f *fixture) events(t *testing.T, now time.Time, query string) (all []string) {
	t.Helper()
	items, _ := f.get(t, now, calendarURL+"calendars/primary/events?"+query)["items"].([]any)
	for _, item := range items {
		body := item.(map[string]any)
		start, _ := body["start"].(map[string]any)
		all = append(all, text(body, "id")+" "+text(body, "summary")+" "+text(start, "dateTime")+text(start, "date"))
	}
	return all
}

const invited = "BEGIN:VCALENDAR\r\nMETHOD:%s\r\nBEGIN:VEVENT\r\nUID:%s@google.com\r\nSUMMARY:Old name\\, and a lo\r\n ng one\r\nDTSTART%s\r\nDTEND%s\r\n%s" +
	"ORGANIZER;CN=\"Bob: the boss\":mailto:bob@example.com\r\nATTENDEE;PARTSTAT=ACCEPTED;CN=Ada:mailto:ada@example.com\r\nBEGIN:VALARM\r\nDESCRIPTION:alarm\r\nEND:VALARM\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func TestTheCalendarIsThatOfTheTime(t *testing.T) {
	was, soon := today.Add(-10*day), today.Add(5*day)
	mail := message(today.Add(-2*day), 1, 1, "bob@example.com", "Invitation", "x", "INBOX")
	note := message(today.Add(-3*day), 2, 2, "bob@example.com", "Invitation", "x", "INBOX")
	f := open(t, asoftest.Account{Until: today.Add(4 * day), Mail: []asoftest.Mail{mail, note}, Events: []string{
		entry("same", was, was, soon),
		entry("later", today.Add(day), today.Add(day), soon),
		entry("renamed", was, today.Add(2*day), soon.Add(day)),
		entry("moved", was, today.Add(2*day), soon.Add(2*day)),
		entry("deleted", was, today.Add(day), soon.Add(3*day), `"status":"cancelled"`),
		entry("mistake", was, today.Add(-day), soon, `"status":"cancelled"`),
		`{"id":"nothing","status":"cancelled","updated":"2021-01-01T00:00:00Z"}`,
	}, Invitations: map[string]string{
		mail.ID: fmt.Sprintf(invited, "REQUEST", "moved", ";TZID=Europe/Lisbon:20210315T100000", ";TZID=Europe/Lisbon:20210315T110000", "SEQUENCE:0\r\n"),
		note.ID: fmt.Sprintf(invited, "REQUEST", "renamed", ";TZID=The boss's own:20210315T100000", ";TZID=The boss's own:20210315T110000", ""),
	}})
	equal(t, "now", f.events(t, today, ""), []string{"moved Old name, and a long one 2021-03-15T10:00:00Z", "same same 2021-03-15T12:00:00Z", "deleted deleted 2021-03-18T12:00:00Z"})
	summary := f.Summary(today)
	equal(t, "left out", []any{summary.Changed, summary.Deleted}, []any{[]string{"renamed"}, []string{"deleted"}})
	equal(t, "before the invitation", f.events(t, today.Add(-5*day), ""), []string{"mistake mistake 2021-03-15T12:00:00Z", "same same 2021-03-15T12:00:00Z", "deleted deleted 2021-03-18T12:00:00Z"})
	equal(t, "in the end", f.events(t, today.Add(3*day), "orderBy=updated"), []string{"same same 2021-03-15T12:00:00Z", "later later 2021-03-15T12:00:00Z", "moved moved 2021-03-17T12:00:00Z", "renamed renamed 2021-03-16T12:00:00Z"})

	old := f.get(t, today, calendarURL+"calendars/"+url.PathEscape(asoftest.Owner)+"/events/moved")
	equal(t, "as it came by mail", []any{old["updated"], old["description"], old["organizer"], old["attendees"], old["etag"]}, []any{mail.At.Format("2006-01-02T15:04:05.000Z"), nil,
		map[string]string{"email": "bob@example.com", "displayName": "Bob: the boss"}, []any{map[string]string{"email": asoftest.Owner, "displayName": "Ada", "responseStatus": "accepted"}}, nil})
	if deleted := f.get(t, today, calendarURL+"calendars/primary/events/deleted"); deleted["updated"] != was.Format(time.RFC3339) || deleted["status"] != "confirmed" {
		t.Error("a deleted entry says that it will be", deleted)
	}
	for _, id := range []string{"later", "renamed", "mistake", "nothing", "none"} {
		if status, _ := f.call(t, today, "GET", calendarURL+"calendars/primary/events/"+id, ""); status != 404 {
			t.Error(id, status)
		}
	}
	equal(t, "between", f.events(t, today, "timeMin=2021-03-15T11:30:00Z&timeMax=2021-03-18T12:00:00Z"), []string{"same same 2021-03-15T12:00:00Z"})
	equal(t, "words", f.events(t, today, "q=boss+LONG"), []string{"moved Old name, and a long one 2021-03-15T10:00:00Z"})
	equal(t, "with deleted ones", len(f.events(t, today, "showDeleted=true")), 4)
	equal(t, "calendars", ids(f.get(t, today, calendarURL+"users/me/calendarList"), "items"), []string{asoftest.Owner})
	first := f.get(t, today, calendarURL+"calendars/primary/events?maxResults=2")
	if first["nextSyncToken"] != nil {
		t.Error("a token for changes that this program cannot tell")
	}
	equal(t, "second page", f.events(t, today, "maxResults=2&pageToken="+first["nextPageToken"].(string)), []string{"deleted deleted 2021-03-18T12:00:00Z"})
	if status, _ := f.call(t, today, "GET", calendarURL+"calendars/primary/events?syncToken=x", ""); status != 410 {
		t.Error(status)
	}

	_, busy := f.call(t, today, "POST", calendarURL+"freeBusy", `{"timeMin":"2021-03-15T00:00:00Z","timeMax":"2021-03-16T00:00:00Z","items":[{"id":"primary"},{"id":"eve"}]}`)
	equal(t, "busy", busy["calendars"].(map[string]any)["primary"], map[string]any{"busy": []any{map[string]string{"start": "2021-03-15T10:00:00Z", "end": "2021-03-15T11:00:00Z"}, map[string]string{"start": "2021-03-15T12:00:00Z", "end": "2021-03-15T13:00:00Z"}}})
	equal(t, "calls", f.google.Calls, nil)

	moments := []time.Time{}
	for now := today; now.Before(today.Add(3 * day)); moments = append(moments, now) {
		now = f.Next(now).UTC()
	}
	equal(t, "moments", moments, []time.Time{today.Add(day), today.Add(2 * day), today.Add(4*day + time.Millisecond)})
}

func TestTheDatesOfASeries(t *testing.T) {
	was := today.Add(-10 * day)
	weekly := func(id string, updated time.Time, more ...string) string {
		return entry(id, was, updated, today.Add(day), append([]string{`"recurrence":["RRULE:FREQ=WEEKLY;COUNT=3"]`}, more...)...)
	}
	single := func(series string, week int, updated, start time.Time, more ...string) string {
		original := today.Add(day + time.Duration(week)*7*day)
		return entry(fmt.Sprintf("%s_%d", series, week), was, updated, start, append([]string{fmt.Sprintf(`"recurringEventId":%q,"originalStartTime":{"dateTime":%q}`, series, original.Format(time.RFC3339))}, more...)...)
	}
	date := func(week int) time.Time { return today.Add(day + time.Duration(week)*7*day) }
	later := today.Add(2 * day)
	mail := message(today.Add(-9*day), 1, 1, "bob@example.com", "Invitation", "x", "INBOX")
	f := open(t, asoftest.Account{Until: today.Add(4 * day), Mail: []asoftest.Mail{mail},
		Events: []string{weekly("gym", was), single("gym", 1, later, date(1).Add(hour)), single("gym", 2, later, date(2), `"status":"cancelled"`), weekly("team", later), weekly("choir", later)},
		Instances: []string{
			single("gym", 0, was, date(0)), single("gym", 1, later, date(1).Add(hour), `"summary":"other gym"`), single("gym", 2, later, date(2), `"status":"cancelled"`),
			single("team", 0, later, date(0)), single("team", 1, later, date(1)), single("choir", 0, later, date(0)),
		},
		Invitations: map[string]string{mail.ID: fmt.Sprintf(invited, "REQUEST", "team", ":20210311T120000Z", ":20210311T124500Z", "RRULE:COUNT=3;FREQ=WEEKLY\r\n") +
			fmt.Sprintf(invited, "REQUEST", "choir", ":20210311T180000Z", ":20210311T190000Z", "RRULE:COUNT=3;FREQ=WEEKLY\r\n")}})

	const old = "Old name, and a long one"
	equal(t, "another rhythm now", f.Summary(today).Changed, []string{"choir", "gym_1"})
	equal(t, "nothing is missing later", f.Summary(later).Changed, []string{})
	equal(t, "single dates", f.events(t, today, "singleEvents=true"), []string{
		"gym_0 gym_0 2021-03-11T12:00:00Z", "team_0 " + old + " 2021-03-11T12:00:00Z", "gym_1 gym 2021-03-18T12:00:00Z", "team_1 " + old + " 2021-03-18T12:00:00Z", "gym_2 gym 2021-03-25T12:00:00Z"})
	equal(t, "single dates later", f.events(t, later, "singleEvents=true"), []string{
		"choir_0 choir_0 2021-03-11T12:00:00Z", "gym_0 gym_0 2021-03-11T12:00:00Z", "team_0 team_0 2021-03-11T12:00:00Z", "team_1 team_1 2021-03-18T12:00:00Z", "gym_1 other gym 2021-03-18T13:00:00Z"})
	equal(t, "one date", f.get(t, today, calendarURL+"calendars/primary/events/team_1")["end"], map[string]string{"dateTime": "2021-03-18T12:45:00Z"})
	gym := f.get(t, today, calendarURL+"calendars/primary/events/gym/instances")
	equal(t, "of one series", ids(gym, "items"), []string{"gym_0", "gym_1", "gym_2"})
}

// An invitation can come late, or again. Only one that is newer than what is
// known says anything new, and none is newer than the last saved version.
func TestOldInvitationsChangeNothing(t *testing.T) {
	was, soon := today.Add(-10*day), today.Add(5*day)
	invite := func(uid, start string, sequence int, stamp time.Time) string {
		return fmt.Sprintf(invited, "REQUEST", uid, ":"+start, ":"+start, fmt.Sprintf("SEQUENCE:%d\r\nDTSTAMP:%s\r\n", sequence, stamp.Format("20060102T150405Z")))
	}
	mail := []asoftest.Mail{}
	came := func(at time.Time) string {
		mail = append(mail, message(at, len(mail)+1, len(mail)+1, "bob@example.com", "Invitation", "x", "INBOX"))
		return mail[len(mail)-1].ID
	}
	invitations := map[string]string{
		came(today.Add(-9 * day)): invite("moved", "20210311T100000Z", 0, today.Add(-9*day)),
		came(today.Add(-7 * day)): invite("moved", "20210313T100000Z", 2, today.Add(-7*day)),
		came(today.Add(-5 * day)): invite("moved", "20210312T100000Z", 1, today.Add(-8*day)), // overtaken
		came(today.Add(-4 * day)): invite("moved", "20210312T110000Z", 2, today.Add(-8*day)), // same number, but older
		came(today.Add(2 * day)):  invite("moved", "20210313T100000Z", 2, today.Add(-7*day)),
		came(today.Add(3 * day)):  invite("same", "20210311T100000Z", 0, today.Add(3*day)), // sent again
	}
	f := open(t, asoftest.Account{Until: today.Add(4 * day), Mail: mail, Invitations: invitations, Events: []string{
		entry("moved", was, today.Add(day), soon, `"sequence":3`), entry("same", was, was, soon, `"sequence":0`),
	}})
	const old = "moved Old name, and a long one "
	for after, want := range map[time.Duration]string{-9 * day: old + "2021-03-11T10:00:00Z", -7 * day: old + "2021-03-13T10:00:00Z", -5 * day: old + "2021-03-13T10:00:00Z",
		-4 * day: old + "2021-03-13T10:00:00Z", 0: old + "2021-03-13T10:00:00Z", day: "moved moved 2021-03-15T12:00:00Z", 2 * day: "moved moved 2021-03-15T12:00:00Z"} {
		if got := f.events(t, today.Add(after), "iCalUID=moved@google.com"); len(got) != 1 || got[0] != want {
			t.Errorf("after %s: %s, want %s", after, got, want)
		}
	}
	equal(t, "sent again", f.events(t, today.Add(3*day), "iCalUID=same@google.com"), []string{"same same 2021-03-15T12:00:00Z"})
}

// One date of a series was moved twice. Its invitation tells where it was first.
func TestADateThatOnlyAnInvitationKnows(t *testing.T) {
	was, first := today.Add(-10*day), today.Add(day)
	next := first.Add(7 * day)
	mail := message(today.Add(-2*day), 1, 1, "bob@example.com", "Invitation", "x", "INBOX")
	moved := entry("gym_1", was, today.Add(2*day), next.Add(5*hour), `"recurringEventId":"gym"`, fmt.Sprintf(`"originalStartTime":{"dateTime":%q}`, next.Format(time.RFC3339)))
	moved = strings.Replace(moved, "gym_1@google.com", "gym@google.com", 1)
	f := open(t, asoftest.Account{Until: today.Add(4 * day), Mail: []asoftest.Mail{mail},
		Events:      []string{entry("gym", was, was, first, `"recurrence":["RRULE:FREQ=WEEKLY;COUNT=2"]`), moved},
		Instances:   []string{moved},
		Invitations: map[string]string{mail.ID: fmt.Sprintf(invited, "REQUEST", "gym", ":20210318T140000Z", ":20210318T150000Z", "RECURRENCE-ID:20210318T120000Z\r\n")}})
	equal(t, "before", f.events(t, today.Add(-3*day), "singleEvents=true"), []string{"gym_1 gym 2021-03-18T12:00:00Z"})
	equal(t, "moved once", f.events(t, today, "singleEvents=true"), []string{"gym_1 Old name, and a long one 2021-03-18T14:00:00Z"})
	equal(t, "moved twice", f.events(t, today.Add(3*day), "singleEvents=true"), []string{"gym_1 gym_1 2021-03-18T17:00:00Z"})
}

func TestInvitationsThatCannotBeRead(t *testing.T) {
	for name, raw := range map[string]string{
		"an answer":        fmt.Sprintf(invited, "REPLY", "a", ":20210311T120000Z", ":20210311T124500Z", ""),
		"an unknown zone":  fmt.Sprintf(invited, "REQUEST", "a", ";TZID=Bob:20210311T120000", ":20210311T124500Z", ""),
		"a time by itself": fmt.Sprintf(invited, "REQUEST", "a", ":20210311T120000", ":20210311T124500Z", ""),
		"nothing":          "",
		"half of it":       "BEGIN:VEVENT\nUID:a",
	} {
		if got := readICS(raw); len(got) != 0 {
			t.Errorf("%s: %+v", name, got)
		}
	}
	whole := readICS(fmt.Sprintf(invited, "CANCEL", "a", ";VALUE=DATE:20210311", ";VALUE=DATE:20210313", "RECURRENCE-ID;VALUE=DATE:20210311\r\n"))
	if len(whole) != 1 || !whole[0].cancelled || whole[0].original == nil || text(whole[0].body["end"].(map[string]any), "date") != "2021-03-13" {
		t.Errorf("%+v", whole)
	}
}
