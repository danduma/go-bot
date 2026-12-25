//go:build sim

package asof

import (
	"maps"
	"strconv"
	"strings"
	"time"
)

// invitation is one entry of an .ics file, in the words of Google's API.
type invitation struct {
	uid       string
	original  map[string]any // the date of a series that this is about, if only one
	cancelled bool
	body      map[string]any
	written   int64 // when this version of it was
}

func (i invitation) about(e *event) bool {
	if e.master == "" || i.original == nil {
		return e.master == "" && i.original == nil
	}
	original, _ := e.versions[0].body["originalStartTime"].(map[string]any)
	if day := text(i.original, "date"); day != "" {
		return day == text(original, "date")
	}
	at := stamp(text(original, "dateTime"))
	return at != 0 && at == stamp(text(i.original, "dateTime"))
}

// version is the entry as the invitation tells it. Of the saved version it uses
// only what stays the same for the life of an entry.
func (i invitation) version(e *event, arrived int64) version {
	body := map[string]any{}
	for _, name := range []string{"kind", "id", "iCalUID", "htmlLink", "created", "creator", "eventType", "recurringEventId", "originalStartTime"} {
		if value, found := e.versions[0].body[name]; found {
			body[name] = value
		}
	}
	maps.Copy(body, i.body)
	body["updated"] = time.UnixMilli(arrived).UTC().Format("2006-01-02T15:04:05.000Z")
	number, _ := i.body["sequence"].(int)
	return version{from: max(arrived, e.created), body: body, deleted: i.cancelled, number: number, said: i.written, invited: true}
}

// readICS reads the entries whose times it understands. A time zone that only
// the file itself explains is not understood, and a guess would be a wrong
// meeting, so such an entry counts as unknown.
func readICS(raw string) (out []invitation) {
	raw = strings.NewReplacer("\r\n ", "", "\r\n\t", "", "\n ", "", "\n\t", "", "\r\n", "\n").Replace(raw)
	method := ""
	var now *invitation
	depth, valid := 0, true
	people, repeats := []any{}, []any{}
	for _, line := range strings.Split(raw, "\n") {
		name, given, value := readLine(line)
		switch {
		case name == "METHOD":
			method = strings.ToUpper(value)
		case name == "BEGIN" && value == "VEVENT":
			now, depth, valid, people, repeats = &invitation{body: map[string]any{"status": "confirmed"}}, 0, true, []any{}, []any{}
		case now == nil:
		case name == "BEGIN": // Such as an alarm, with a description of its own.
			depth++
		case name == "END" && value == "VEVENT":
			if len(people) > 0 {
				now.body["attendees"] = people
			}
			if len(repeats) > 0 {
				now.body["recurrence"] = repeats
			}
			if now.body["end"] == nil {
				now.body["end"] = now.body["start"]
			}
			now.cancelled = now.cancelled || method == "CANCEL"
			// An answer to an invitation says little about the entry itself.
			if valid && now.uid != "" && now.body["start"] != nil && method != "REPLY" && method != "COUNTER" {
				out = append(out, *now)
			}
			now = nil
		case name == "END":
			depth--
		case depth > 0:
		case name == "UID":
			now.uid = value
		case name == "SUMMARY":
			now.body["summary"] = plain(value)
		case name == "DESCRIPTION":
			now.body["description"] = plain(value)
		case name == "LOCATION":
			now.body["location"] = plain(value)
		case name == "SEQUENCE":
			now.body["sequence"], _ = strconv.Atoi(value)
		case name == "DTSTAMP":
			if at, err := time.Parse("20060102T150405Z", value); err == nil {
				now.written = at.UnixMilli()
			}
		case name == "STATUS":
			now.cancelled = strings.EqualFold(value, "CANCELLED")
		case name == "TRANSP" && strings.EqualFold(value, "TRANSPARENT"):
			now.body["transparency"] = "transparent"
		case name == "DTSTART", name == "DTEND", name == "RECURRENCE-ID":
			body, ok := readTime(given, value)
			valid = valid && ok
			switch name {
			case "DTSTART":
				now.body["start"] = body
			case "DTEND":
				now.body["end"] = body
			default:
				now.original = body
			}
		case name == "RRULE", name == "EXDATE", name == "RDATE":
			repeats = append(repeats, line)
		case name == "ORGANIZER":
			now.body["organizer"] = person(given, value)
		case name == "ATTENDEE":
			each := person(given, value)
			answer := map[string]string{"ACCEPTED": "accepted", "DECLINED": "declined", "TENTATIVE": "tentative"}[strings.ToUpper(given["PARTSTAT"])]
			if answer == "" {
				answer = "needsAction"
			}
			each["responseStatus"] = answer
			people = append(people, each)
		}
	}
	return out
}

func readLine(line string) (name string, given map[string]string, value string) {
	quoted := false
	end := strings.IndexFunc(line, func(r rune) bool {
		if r == '"' {
			quoted = !quoted
		}
		return r == ':' && !quoted
	})
	if end < 0 {
		return "", nil, ""
	}
	parts := strings.Split(line[:end], ";")
	given = map[string]string{}
	for _, part := range parts[1:] {
		key, value, _ := strings.Cut(part, "=")
		given[strings.ToUpper(key)] = strings.Trim(value, `"`)
	}
	return strings.ToUpper(parts[0]), given, strings.TrimSpace(line[end+1:])
}

func plain(value string) string {
	return strings.NewReplacer(`\n`, "\n", `\N`, "\n", `\,`, ",", `\;`, ";", `\\`, `\`).Replace(value)
}

func person(given map[string]string, value string) map[string]any {
	out := map[string]any{"email": strings.TrimPrefix(strings.TrimPrefix(value, "mailto:"), "MAILTO:")}
	if name := given["CN"]; name != "" && name != out["email"] {
		out["displayName"] = name
	}
	return out
}

func readTime(given map[string]string, value string) (body map[string]any, ok bool) {
	if len(value) == len("20060102") {
		at, err := time.Parse("20060102", value)
		return map[string]any{"date": at.Format(time.DateOnly)}, err == nil
	}
	zone, name := time.UTC, "UTC"
	if text, utc := strings.CutSuffix(value, "Z"); utc {
		value = text
	} else {
		var err error
		if name = given["TZID"]; name == "" {
			return nil, false
		}
		if zone, err = time.LoadLocation(name); err != nil {
			return nil, false
		}
	}
	at, err := time.ParseInLocation("20060102T150405", value, zone)
	return map[string]any{"dateTime": at.Format(time.RFC3339), "timeZone": name}, err == nil
}
