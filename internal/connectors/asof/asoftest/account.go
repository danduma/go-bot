//go:build sim

// Package asoftest makes up a saved account and a Google for tests.
package asoftest

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// Schema is what sim/kamisim/private.py writes.
const Schema = `CREATE TABLE about(key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE mail(id TEXT PRIMARY KEY, thread TEXT, date INTEGER, labels TEXT, history TEXT, body BLOB);
CREATE TABLE history(id INTEGER PRIMARY KEY, body TEXT);
CREATE TABLE labels(at REAL PRIMARY KEY, body TEXT);
CREATE TABLE calendars(id TEXT PRIMARY KEY, body TEXT);
CREATE TABLE events(calendar TEXT, id TEXT, updated TEXT, body TEXT, PRIMARY KEY(calendar, id, updated));
CREATE TABLE instances(calendar TEXT, id TEXT, body TEXT, PRIMARY KEY(calendar, id));
CREATE TABLE invitations(mail TEXT, part TEXT, body TEXT, PRIMARY KEY(mail, part));`

const Owner = "ada@example.com"

type Mail struct {
	ID, Thread    string
	At            time.Time // when it arrived; an ID says so too
	Date          time.Time // if it was held up on its way
	From, Subject string
	Text          string
	Labels        []string // at the time of the copy
	History       int
	Older         bool // the copy has only the id
	Binned        bool // the owner put it in the bin after the copy was made
}

// ID makes a message id of a time, as Gmail does.
func ID(at time.Time, n int) string { return strconv.FormatInt(at.UnixMilli()<<20|int64(n), 16) }

func (m Mail) date() time.Time {
	if m.Date.IsZero() {
		return m.At
	}
	return m.Date
}

// Body is the message as Google returns it.
func (m Mail) Body() map[string]any {
	return map[string]any{"id": m.ID, "threadId": m.Thread, "labelIds": m.Labels, "historyId": strconv.Itoa(m.History), "snippet": m.Text,
		"internalDate": strconv.FormatInt(m.date().UnixMilli(), 10), "payload": map[string]any{"mimeType": "text/plain",
			"headers": []any{map[string]string{"name": "From", "value": m.From}, map[string]string{"name": "To", "value": Owner}, map[string]string{"name": "Subject", "value": m.Subject}},
			"body":    map[string]any{"data": base64.RawURLEncoding.EncodeToString([]byte(m.Text))}}}
}

type Account struct {
	Until       time.Time
	Mail        []Mail
	History     []string // JSON
	Labels      []string // of the owner's own making
	Events      []string // JSON, in the owner's calendar
	Instances   []string
	Invitations map[string]string // by message
}

// Save writes the archive and returns its path.
func (a Account) Save(t testing.TB) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archive.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	text := func(value any) string {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	run(Schema)
	run("INSERT INTO about VALUES('owner',?),('until',?)", Owner, strconv.FormatInt(a.Until.UnixMilli(), 10))
	for _, m := range a.Mail {
		if m.Older {
			run("INSERT INTO mail(id, thread) VALUES(?,?)", m.ID, m.Thread)
			continue
		}
		body := m.Body()
		delete(body, "labelIds")
		delete(body, "historyId")
		var packed bytes.Buffer
		w := zlib.NewWriter(&packed)
		_, _ = io.WriteString(w, text(body))
		_ = w.Close()
		run("INSERT INTO mail VALUES(?,?,?,?,?,?)", m.ID, m.Thread, m.date().UnixMilli(), text(m.Labels), strconv.Itoa(m.History), packed.Bytes())
	}
	for _, record := range a.History {
		var id struct{ ID string }
		if err := json.Unmarshal([]byte(record), &id); err != nil {
			t.Fatal(err)
		}
		run("INSERT INTO history VALUES(?,?)", id.ID, record)
	}
	labels := []any{}
	for _, id := range []string{"INBOX", "UNREAD", "SENT", "TRASH", "SPAM", "DRAFT", "STARRED", "IMPORTANT", "CATEGORY_UPDATES"} {
		labels = append(labels, map[string]string{"id": id, "name": id, "type": "system"})
	}
	for i, name := range a.Labels {
		labels = append(labels, map[string]string{"id": fmt.Sprintf("Label_%d", i+1), "name": name, "type": "user"})
	}
	run("INSERT INTO labels VALUES(1,?)", text(map[string]any{"labels": labels}))
	run("INSERT INTO calendars VALUES(?,?)", Owner, text(map[string]any{"id": Owner, "summary": "Ada", "primary": true, "timeZone": "UTC", "accessRole": "owner"}))
	for _, raw := range a.Events {
		var e struct{ ID, Updated string }
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			t.Fatal(err)
		}
		run("INSERT INTO events VALUES(?,?,?,?)", Owner, e.ID, e.Updated, raw)
	}
	for _, raw := range a.Instances {
		var e struct{ ID string }
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			t.Fatal(err)
		}
		run("INSERT INTO instances VALUES(?,?,?)", Owner, e.ID, raw)
	}
	for mail, ics := range a.Invitations {
		run("INSERT INTO invitations VALUES(?,'0',?)", mail, ics)
	}
	return path
}

// Google finds words in all mail of an account, whenever it arrived, and knows
// the labels of today. It understands only what the gate should send.
type Google struct {
	T     testing.TB
	Mail  []Mail
	Scope string

	mu       sync.Mutex
	Searches []string
	Calls    []string
	Tokens   int
	// Lasts is for how many seconds an access token is good, or zero for an hour.
	Lasts int
	// Refuse is the status of the next answers, one after the other.
	Refuse []int
	// Broken is the error of a network that does not reach Google.
	Broken error
}

func (g *Google) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.Calls = append(g.Calls, r.Method+" "+r.URL.Host+r.URL.Path)
	if g.Broken != nil {
		return nil, g.Broken
	}
	answer := func(status int, value any) (*http.Response, error) {
		raw, _ := json.Marshal(value)
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(raw)), Request: r}, nil
	}
	if r.URL.Host == "oauth2.googleapis.com" {
		g.Tokens++
		return answer(200, map[string]any{"access_token": fmt.Sprintf("access-%d", g.Tokens), "expires_in": cmp.Or(g.Lasts, 3600), "scope": g.Scope})
	}
	if r.Method != http.MethodGet || r.URL.Host != "gmail.googleapis.com" {
		g.T.Errorf("Google got %s %s", r.Method, r.URL)
		return answer(500, nil)
	}
	if len(g.Refuse) > 0 {
		status := g.Refuse[0]
		g.Refuse = g.Refuse[1:]
		return answer(status, map[string]any{"error": map[string]any{"message": "rateLimitExceeded"}})
	}
	const messages = "/gmail/v1/users/me/messages"
	if id, one := strings.CutPrefix(r.URL.Path, messages+"/"); one {
		id, attachment, _ := strings.Cut(id, "/attachments/")
		for _, m := range g.Mail {
			if m.ID == id && attachment != "" {
				return answer(200, map[string]string{"data": "ZmlsZQ"})
			} else if m.ID == id {
				return answer(200, m.Body())
			}
		}
		return answer(404, nil)
	}
	query := r.URL.Query().Get("q")
	g.Searches = append(g.Searches, query)
	found := []any{}
	for _, m := range g.Mail { // They are given newest first.
		if (!m.Binned || r.URL.Query().Get("includeSpamTrash") == "true") && finds(g.T, query, m) {
			found = append(found, map[string]string{"id": m.ID, "threadId": m.Thread})
		}
	}
	out := map[string]any{"messages": found}
	if token := r.URL.Query().Get("pageToken"); token == "" && len(found) > 2 {
		out["messages"], out["nextPageToken"] = found[:2], "rest"
	} else if token != "" {
		out["messages"] = found[2:]
	}
	return answer(200, out)
}

// finds knows words, "-", from:, in:, is:, dates in seconds, and brackets.
func finds(t testing.TB, query string, m Mail) bool {
	tokens := strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ", "{", " { ", "}", " } ", "-", " - ").Replace(strings.ToLower(query)))
	one := func(term string) bool {
		name, value, found := strings.Cut(term, ":")
		seconds, _ := strconv.ParseInt(value, 10, 64)
		switch {
		case !found:
			return strings.Contains(strings.ToLower(m.From+" "+m.Subject+" "+m.Text), strings.Trim(term, `"`))
		case name == "from":
			return strings.Contains(strings.ToLower(m.From), value)
		case name == "after":
			return m.At.Unix() >= seconds // Gmail goes by the arrival, not by the date.
		case name == "before":
			return m.At.Unix() < seconds
		case name == "in" || name == "is" || name == "label":
			return strings.Contains(strings.ToLower(strings.Join(m.Labels, " ")), value)
		}
		t.Errorf("the made-up Google does not understand %q", query)
		return false
	}
	var next func() bool
	group := func(closing string, every bool) bool {
		result := every
		for len(tokens) > 0 && tokens[0] != closing {
			if holds := next(); holds != every {
				result = holds
			}
		}
		tokens = tokens[min(1, len(tokens)):]
		return result
	}
	next = func() bool {
		token := tokens[0]
		tokens = tokens[1:]
		switch token {
		case "-":
			return !next()
		case "(":
			return group(")", true)
		case "{":
			return group("}", false)
		}
		return one(token)
	}
	return group("", true)
}
