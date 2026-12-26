package accounts

import (
	"net/url"
	"path"
	"slices"
	"strings"
)

// Part is one kind of data in an account that the owner can allow by itself, such
// as mail without the calendar. Its ID is that of the Source with the same data.
type Part struct {
	ID string
	// Read and Write are the permissions to ask the service for.
	Read, Write []string
	// Holds tells whether an address of the service's API belongs to this part. The
	// path is in lower case.
	Holds func(host, path string) bool
}

// Parts returns what the owner can choose between, or nil if the account is only
// allowed as a whole.
func (s Service) Parts() []Part {
	if s.OAuth == nil {
		return nil
	}
	return s.OAuth.Parts
}

// PartName is what the owner calls a part.
func (s Service) PartName(id string) string {
	for _, source := range s.Sources {
		if source.ID == id {
			return source.Name
		}
	}
	return id
}

// Scopes lists the permissions to ask for. An account with parts asks only for
// those in read, and for changes only in those that are in change too. It asks for
// reading beside changes, so that refusing the changes does not take reading away.
func (s Service) Scopes(write bool, read, change []string) []string {
	if len(s.OAuth.Parts) == 0 {
		if write {
			return s.OAuth.Write
		}
		return s.OAuth.Read
	}
	scopes := slices.Clone(s.OAuth.Read)
	for _, part := range s.OAuth.Parts {
		if !slices.Contains(read, part.ID) {
			continue
		}
		scopes = append(scopes, part.Read...)
		if slices.Contains(change, part.ID) {
			scopes = append(scopes, part.Write...)
		}
	}
	return scopes
}

// Allows tells what the service itself lets Kami do with a part. The answer to a
// sign-in says so, because the owner can refuse single permissions there.
func (s Service) Allows(g Grant, id string) (read, write bool) {
	if g.Access == "" && g.Refresh == "" {
		return false, false
	}
	if len(g.Scopes) == 0 { // Saved before single permissions were kept.
		return true, g.Write
	}
	i := slices.IndexFunc(s.Parts(), func(p Part) bool { return p.ID == id })
	if i < 0 {
		return false, false
	}
	part := s.OAuth.Parts[i]
	has := func(scope string) bool {
		return slices.ContainsFunc(g.Scopes, func(given string) bool { return scopeName(given) == scopeName(scope) })
	}
	all := func(scopes []string) bool {
		return !slices.ContainsFunc(scopes, func(scope string) bool { return !has(scope) })
	}
	write = all(part.Write)
	// The first permission for changes includes reading.
	return all(part.Read) || has(part.Write[0]), write
}

// Microsoft lists its permissions with or without the address of the API.
func scopeName(scope string) string {
	return strings.TrimPrefix(strings.ToLower(scope), "https://graph.microsoft.com/")
}

// PartOf names the part that an address belongs to, or "" if none claims it.
func (s Service) PartOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	at := strings.ToLower(u.Path)
	// A path with steps back or empty steps could end somewhere else.
	if at != path.Clean(at) && at != path.Clean(at)+"/" {
		return ""
	}
	for _, part := range s.Parts() {
		if part.Holds(strings.ToLower(u.Hostname()), at) {
			return part.ID
		}
	}
	return ""
}

func under(at string, roots ...string) bool {
	return slices.ContainsFunc(roots, func(root string) bool { return strings.HasPrefix(at, root) })
}

const googleScope = "https://www.googleapis.com/auth/"

var googleParts = []Part{
	{ID: "mail", Read: []string{googleScope + "gmail.readonly"}, Write: []string{googleScope + "gmail.modify"}, Holds: func(host, at string) bool {
		return host == "gmail.googleapis.com" && under(at, "/gmail/", "/upload/gmail/") || host == "www.googleapis.com" && under(at, "/gmail/", "/upload/gmail/")
	}},
	{ID: "calendar", Read: []string{googleScope + "calendar.readonly"}, Write: []string{googleScope + "calendar"}, Holds: func(host, at string) bool {
		return host == "www.googleapis.com" && under(at, "/calendar/")
	}},
	{ID: "files", Read: []string{googleScope + "drive.readonly"}, Write: []string{googleScope + "drive"}, Holds: func(host, at string) bool {
		return host == "www.googleapis.com" && under(at, "/drive/", "/upload/drive/") ||
			slices.Contains([]string{"docs.googleapis.com", "sheets.googleapis.com", "slides.googleapis.com"}, host) && !under(at, "/batch")
	}},
}

// graphStep is the first step of a path that names data, such as "messages" in
// /v1.0/me/messages or /v1.0/users/{id}/messages.
func graphStep(at string) string {
	steps := strings.Split(strings.Trim(at, "/"), "/")
	switch {
	case len(steps) > 2 && steps[1] == "me":
		steps = steps[2:]
	case len(steps) > 3 && steps[1] == "users":
		steps = steps[3:]
	case len(steps) > 1:
		steps = steps[1:]
	}
	step, _, _ := strings.Cut(steps[0], "(")
	return step
}

func graphPart(id string, read, write []string, steps ...string) Part {
	return Part{ID: id, Read: read, Write: write, Holds: func(_, at string) bool { return slices.Contains(steps, graphStep(at)) }}
}

var microsoftParts = []Part{
	graphPart("mail", []string{"Mail.Read"}, []string{"Mail.ReadWrite", "Mail.Send"}, "messages", "mailfolders", "sendmail", "inferenceclassification"),
	graphPart("calendar", []string{"Calendars.Read"}, []string{"Calendars.ReadWrite"}, "events", "calendar", "calendars", "calendarview", "calendargroups", "findmeetingtimes", "reminderview"),
	graphPart("files", []string{"Files.Read.All"}, []string{"Files.ReadWrite.All"}, "drive", "drives", "shares"),
}
