//go:build sim

package asof

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/internal/connectors/asof/asoftest"
)

var (
	today = time.Date(2021, 3, 10, 12, 0, 0, 0, time.UTC)
	hour  = time.Hour
	day   = 24 * time.Hour
)

const (
	gmailURL    = "https://gmail.googleapis.com/gmail/v1/users/me/"
	calendarURL = "https://www.googleapis.com/calendar/v3/"
)

func message(at time.Time, n int, thread int, from, subject, text string, labels ...string) asoftest.Mail {
	return asoftest.Mail{ID: asoftest.ID(at, n), Thread: asoftest.ID(today.Add(-2000*day), thread), At: at, From: from, Subject: subject, Text: text, Labels: labels, History: 50}
}

type fixture struct {
	*Gate
	google *asoftest.Google
	notes  string
	stored string
}

func open(t *testing.T, a asoftest.Account, everything ...asoftest.Mail) *fixture {
	t.Helper()
	f := &fixture{google: &asoftest.Google{T: t, Mail: append(slices.Clone(everything), a.Mail...), Scope: "https://www.googleapis.com/auth/gmail.readonly https://www.googleapis.com/auth/calendar.readonly"}}
	f.stored = t.TempDir()
	f.notes = filepath.Join(t.TempDir(), "notes.jsonl")
	f.Gate = f.again(t, a.Save(t))
	return f
}

func (f *fixture) again(t *testing.T, archive string) *Gate {
	t.Helper()
	gate, err := Open(Options{Archive: archive, Stored: f.stored, Notes: f.notes, Google: f.google})
	if err != nil {
		t.Fatal(err)
	}
	gate.pace = 0
	t.Cleanup(func() {
		if err := gate.Close(); err != nil {
			t.Error(err)
		}
	})
	return gate
}

func (f *fixture) call(t *testing.T, now time.Time, method, address, body string) (int, map[string]any) {
	t.Helper()
	defer clock.Start(now)()
	r, err := http.NewRequestWithContext(t.Context(), method, address, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer access")
	res, err := f.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return res.StatusCode, out
}

func (f *fixture) get(t *testing.T, now time.Time, address string) map[string]any {
	t.Helper()
	status, out := f.call(t, now, "GET", address, "")
	if status != 200 {
		t.Fatalf("%s: %d %v", address, status, out)
	}
	return out
}

// ids lists one name of each of the items.
func ids(out map[string]any, list string) (all []string) {
	items, _ := out[list].([]any)
	for _, item := range items {
		all = append(all, item.(map[string]any)["id"].(string))
	}
	return all
}

func (f *fixture) find(t *testing.T, now time.Time, search string) []string {
	t.Helper()
	return ids(f.get(t, now, gmailURL+"messages?"+url.Values{"q": {search}}.Encode()), "messages")
}

func (f *fixture) lines(t *testing.T, kind string) (out []string) {
	t.Helper()
	raw, err := os.ReadFile(f.notes)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		if strings.Contains(line, `"kind":"`+kind+`"`) {
			out = append(out, line)
		}
	}
	return out
}

func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if !bytes.Equal(a, b) {
		t.Errorf("%s: got %s, want %s", what, a, b)
	}
}

// Every way to a message that has not arrived yet answers as if it did not exist.
func TestLaterMailIsInvisible(t *testing.T) {
	trip := message(today.Add(-3*day), 1, 1, "bob@example.com", "Trip", "Lisbon in May", "INBOX", "UNREAD")
	answer := message(today.Add(2*hour), 2, 1, "bob@example.com", "Re: Trip", "Lisbon is cancelled", "INBOX", "UNREAD")
	other := message(today.Add(-day), 3, 2, "eve@example.com", "Lunch", "Tuesday", "INBOX")
	f := open(t, asoftest.Account{Until: today.Add(5 * day), Mail: []asoftest.Mail{answer, other, trip}, Labels: []string{"Later only"}})

	equal(t, "listing", f.find(t, today, ""), []string{other.ID, trip.ID})
	equal(t, "sync", f.find(t, today, "newer_than:1y -in:spam -in:trash"), []string{other.ID, trip.ID})
	equal(t, "search", f.find(t, today, "lisbon"), []string{trip.ID})
	equal(t, "search for the later one", f.find(t, today, "cancelled"), nil)
	for _, address := range []string{"messages/" + answer.ID, "messages/" + answer.ID + "?format=raw", "messages/" + answer.ID + "/attachments/a1", "messages/123", "threads/123", "drafts/1", "labels/Label_1"} {
		if status, _ := f.call(t, today, "GET", gmailURL+address, ""); status != 404 {
			t.Errorf("%s answered %d", address, status)
		}
	}
	list := f.get(t, today, gmailURL+"messages?maxResults=1")
	equal(t, "count", list["resultSizeEstimate"], 2)
	equal(t, "next page", ids(f.get(t, today.Add(3*hour), gmailURL+"messages?pageToken="+list["nextPageToken"].(string)), "messages"), []string{trip.ID})
	if list := f.get(t, today, gmailURL+"messages"); list["nextPageToken"] != nil {
		t.Error("the last page points to another")
	}
	threads := f.get(t, today, gmailURL+"threads")["threads"].([]any)
	equal(t, "threads", threads[1], map[string]any{"id": trip.Thread, "snippet": "Lisbon in May", "historyId": "50"})
	equal(t, "thread", len(f.get(t, today, gmailURL+"threads/"+trip.Thread)["messages"].([]any)), 1)
	equal(t, "thread later", len(f.get(t, today.Add(2*hour), gmailURL+"threads/"+trip.Thread)["messages"].([]any)), 2)
	profile := f.get(t, today, gmailURL+"profile")
	equal(t, "profile", []any{profile["emailAddress"], profile["messagesTotal"], profile["threadsTotal"]}, []any{asoftest.Owner, 2, 2})
	equal(t, "label count", f.get(t, today, gmailURL+"labels/INBOX")["messagesTotal"], 2)
	equal(t, "at its time", f.find(t, today.Add(2*hour), "cancelled"), []string{answer.ID})

	// Words are looked up once, and the same answer serves every moment.
	equal(t, "searches", len(f.google.Searches), 2)
	for _, call := range f.google.Calls {
		if !strings.HasPrefix(call, "GET ") {
			t.Error(call)
		}
	}
	// Nobody knows what happened after the copy was made.
	if status, out := f.call(t, today.Add(6*day), "GET", gmailURL+"messages", ""); status != 403 || !strings.Contains(out["error"].(map[string]any)["message"].(string), "ends at") {
		t.Error(status, out)
	}
}

// Its date is when it was sent. The owner had it only later.
func TestMailThatWasHeldUpArrivesLate(t *testing.T) {
	late := message(today.Add(3*hour), 1, 1, "shop@example.com", "Parcel", "On its way", "INBOX", "UNREAD")
	late.Date = today.Add(-hour)
	next := message(today.Add(2*hour), 2, 2, "eve@example.com", "Lunch", "Tuesday", "INBOX")
	f := open(t, asoftest.Account{Until: today.Add(day), Mail: []asoftest.Mail{late, next}})
	equal(t, "before", f.find(t, today, "parcel"), nil)
	now := today.Add(4 * hour)
	equal(t, "after, sorted by arrival", f.find(t, now, ""), []string{late.ID, next.ID})
	for search, want := range map[string][]string{"newer_than:2h": {late.ID, next.ID}, "newer_than:1h": {late.ID}, "older_than:1h": {next.ID}, "older_than:90m": nil,
		"after:" + strconv.FormatInt(today.Add(150*time.Minute).Unix(), 10): {late.ID}, "before:" + strconv.FormatInt(today.Unix(), 10): nil} {
		equal(t, search, f.find(t, now, search), want)
	}
	equal(t, "first moment", f.Next(today).UTC(), today.Add(2*hour))
	equal(t, "second moment", f.Next(today.Add(2*hour)).UTC(), today.Add(3*hour))
	equal(t, "the end", f.Next(today.Add(3*hour)).UTC(), today.Add(day+time.Millisecond))
}

// The owner's own mail gets its id a moment before it is sent.
func TestSentMailIsSeenWhenItWasSent(t *testing.T) {
	mine := message(today, 1, 1, asoftest.Owner, "Trip", "In May", "SENT")
	mine.Date = today.Add(20 * time.Second)
	skewed := message(today, 2, 2, "eve@example.com", "Lunch", "My clock is fast", "INBOX")
	skewed.Date = today.Add(5 * hour)
	f := open(t, asoftest.Account{Until: today.Add(day), Mail: []asoftest.Mail{skewed, mine}})
	equal(t, "while it is sent", f.find(t, today, ""), nil)
	equal(t, "sent", f.find(t, today.Add(20*time.Second), ""), []string{mine.ID})
	equal(t, "received", f.find(t, skewed.Date, ""), []string{skewed.ID, mine.ID})
}

func TestReceivedMailWaitsForInternalDate(t *testing.T) {
	old := message(today.Add(-day), 1, 1, "bob@example.com", "Trip", "Original plan", "INBOX", "UNREAD")
	late := message(today, 2, 1, "bob@example.com", "Re: Trip", "Changed plan", "INBOX", "UNREAD")
	laterThread := message(today, 3, 2, "eve@example.com", "Lunch", "New plan", "INBOX", "UNREAD")
	late.Date, laterThread.Date = today.Add(5*hour), today.Add(5*hour)
	f := open(t, asoftest.Account{Until: today.Add(day), Mail: []asoftest.Mail{old, late, laterThread}})

	for _, now := range []time.Time{today, late.Date.Add(-time.Millisecond)} {
		for _, path := range []string{"messages/" + late.ID, "messages/" + laterThread.ID, "threads/" + laterThread.Thread} {
			if status, _ := f.call(t, now, "GET", gmailURL+path, ""); status != http.StatusNotFound {
				t.Errorf("%s at %s answered %d, want 404", path, now, status)
			}
		}
		for _, query := range []string{"", "plan", "newer_than:1y -in:spam -in:trash"} {
			equal(t, "messages "+query, f.find(t, now, query), []string{old.ID})
		}
		equal(t, "existing thread", ids(f.get(t, now, gmailURL+"threads/"+old.Thread), "messages"), []string{old.ID})
		threads := f.get(t, now, gmailURL+"threads")
		equal(t, "thread listing", ids(threads, "threads"), []string{old.Thread})
		equal(t, "thread snippet", threads["threads"].([]any)[0].(map[string]any)["snippet"], old.Text)
		page := f.get(t, now, gmailURL+"messages?maxResults=1")
		equal(t, "count", page["resultSizeEstimate"], 1)
		equal(t, "next page", page["nextPageToken"], nil)
		equal(t, "profile count", f.get(t, now, gmailURL+"profile")["messagesTotal"], 1)
		equal(t, "label count", f.get(t, now, gmailURL+"labels/INBOX")["messagesTotal"], 1)
	}
	equal(t, "next arrival", f.Next(today).UTC(), late.Date)
	equal(t, "at internalDate", f.get(t, late.Date, gmailURL+"messages/"+late.ID)["internalDate"], strconv.FormatInt(late.Date.UnixMilli(), 10))
	equal(t, "thread at internalDate", ids(f.get(t, late.Date, gmailURL+"threads/"+old.Thread), "messages"), []string{old.ID, late.ID})
	equal(t, "new thread at internalDate", ids(f.get(t, late.Date, gmailURL+"threads/"+laterThread.Thread), "messages"), []string{laterThread.ID})
	equal(t, "listing at internalDate", f.find(t, late.Date, ""), []string{laterThread.ID, late.ID, old.ID})
}

// Two messages can be delivered in another order than Gmail stored them in.
func TestMailIsNotSeenBeforeAnEarlierDelivery(t *testing.T) {
	checked := message(today, 1, 1, "bob@example.com", "Contract", "attached", "INBOX")
	quick := message(today.Add(10*time.Minute), 2, 2, "eve@example.com", "Lunch", "Tuesday", "INBOX")
	added := func(id string, m asoftest.Mail) string {
		return `{"id":"` + id + `","messagesAdded":[{"message":{"id":"` + m.ID + `","threadId":"x","labelIds":["INBOX"]}}]}`
	}
	f := open(t, asoftest.Account{Until: today.Add(day), Mail: []asoftest.Mail{quick, checked}, History: []string{added("51", quick), added("52", checked)}})
	equal(t, "still held back", f.find(t, today.Add(5*time.Minute), ""), nil)
	equal(t, "both there", f.find(t, today.Add(10*time.Minute), ""), []string{quick.ID, checked.ID})
}

// Gmail puts a thread where the oldest of its messages stands that was found.
func TestTheOrderOfThreads(t *testing.T) {
	old := message(today.Add(-9*day), 1, 1, "bob@example.com", "Trip", "one tea", "INBOX")
	middle := message(today.Add(-5*day), 2, 2, "eve@example.com", "Lunch", "two tea", "INBOX")
	answer := message(today.Add(-day), 3, 1, "bob@example.com", "Re: Trip", "three tea", "INBOX", "UNREAD")
	ancient := message(today.Add(-900*day), 4, 5, "bob@example.com", "Old", "tea of old", "INBOX")
	late := message(today.Add(-hour), 5, 5, "bob@example.com", "Re: Old", "new tea", "INBOX")
	other := message(today.Add(-901*day), 6, 6, "bob@example.com", "Older", "older tea", "INBOX")
	ancient.Older, other.Older = true, true
	f := open(t, asoftest.Account{Until: today, Mail: []asoftest.Mail{late, answer, middle, old, ancient, other}})
	threads := func(query string) []string { return ids(f.get(t, today, gmailURL+"threads?"+query), "threads") }
	equal(t, "all of each thread", threads("q=newer_than:30d"), []string{late.Thread, middle.Thread, old.Thread})
	equal(t, "only the answer is found", threads("q=newer_than:2d"), []string{late.Thread, answer.Thread})
	equal(t, "by label", threads("labelIds=UNREAD&q=newer_than:1y"), []string{answer.Thread})
	for _, query := range []string{"", "q=tea"} { // The place of a thread can depend on its oldest mail.
		equal(t, query+" first page", threads("maxResults=2&"+query), []string{middle.Thread, old.Thread})
		equal(t, query+" whole", threads(query), []string{middle.Thread, old.Thread, ancient.Thread, other.Thread})
	}
}

// Its owner binned it only after the copy was made.
func TestMailBinnedLaterIsFoundByItsWords(t *testing.T) {
	binned := message(today.Add(-day), 1, 1, "shop@example.com", "Parcel", "your tea", "INBOX")
	older := message(today.Add(-900*day), 2, 2, "shop@example.com", "Parcel", "your old tea", "INBOX")
	gone := message(today.Add(-2*day), 3, 3, "shop@example.com", "Parcel", "bad tea", "TRASH")
	unknown := message(today.Add(-3*day), 4, 4, "shop@example.com", "Parcel", "in the bin already", "TRASH")
	binned.Binned, older.Binned, older.Older, gone.Binned, unknown.Binned = true, true, true, true, true
	f := open(t, asoftest.Account{Until: today, Mail: []asoftest.Mail{binned, gone, older}, History: []string{
		`{"id":"49","messagesAdded":[{"message":{"id":"` + gone.ID + `","labelIds":["INBOX"]}}]}`, `{"id":"50","labelsAdded":[{"message":{"id":"` + gone.ID + `"},"labelIds":["TRASH"]}]}`}},
		unknown)
	for _, search := range []string{"parcel", "parcel -in:trash", "parcel -in:spam -in:trash"} {
		equal(t, search, f.find(t, today, search), []string{binned.ID, older.ID})
	}
	equal(t, "before it was binned", f.find(t, today.Add(-2*day), "parcel"), []string{gone.ID, older.ID})
}

// At a moment before the window, mail that is not whole can lie in the future.
func TestOldMailHasAnArrivalToo(t *testing.T) {
	first := message(today.Add(-900*day), 1, 1, "bob@example.com", "One", "tea", "INBOX")
	second := message(today.Add(-800*day), 2, 2, "bob@example.com", "Two", "tea", "INBOX")
	first.Older, second.Older = true, true
	f := open(t, asoftest.Account{Until: today, Mail: []asoftest.Mail{message(today, 3, 3, "bob@example.com", "Three", "tea"), second, first}})
	now := today.Add(-850 * day)
	for _, search := range []string{"tea", ""} {
		equal(t, "messages "+search, f.find(t, now, search), []string{first.ID})
		equal(t, "threads "+search, ids(f.get(t, now, gmailURL+"threads?q="+search), "threads"), []string{first.Thread})
	}
}

func TestACopyWithAHoleIsRefused(t *testing.T) {
	missing := message(today.Add(-day), 1, 1, "bob@example.com", "One", "tea", "INBOX")
	missing.Older = true
	a := asoftest.Account{Until: today, Mail: []asoftest.Mail{message(today, 2, 2, "bob@example.com", "Two", "tea"), missing, message(today.Add(-2*day), 3, 3, "bob@example.com", "Three", "tea")}}
	if _, err := Open(Options{Archive: a.Save(t), Stored: t.TempDir(), Notes: filepath.Join(t.TempDir(), "notes")}); err == nil || !strings.Contains(err.Error(), "1 message") {
		t.Fatal(err)
	}
}

// What one run has asked must not change what another sees.
func TestEstimatesDoNotDependOnEarlierRuns(t *testing.T) {
	a := asoftest.Account{Until: today, Mail: []asoftest.Mail{message(today.Add(-day), 1, 1, "bob@example.com", "New", "tea")}}
	for i := range 6 {
		m := message(today.Add(-time.Duration(800+i)*day), i, 10+i, "bob@example.com", "Old", "tea")
		m.Older = true
		a.Mail = append(a.Mail, m)
	}
	f := open(t, a)
	const page = gmailURL + "messages?maxResults=2&q=tea"
	first := f.get(t, today, page)
	equal(t, "everything", len(f.find(t, today, "tea")), 7)
	f.Gate = f.again(t, a.Save(t))
	equal(t, "the same page", f.get(t, today, page), first)
}

func TestAnUnknownAndALaterLabelAreTheSame(t *testing.T) {
	m := message(today.Add(-day), 1, 1, "bob@example.com", "New", "x", "INBOX")
	later := message(today.Add(day), 2, 2, "bob@example.com", "Later", "x", "INBOX", "Label_1")
	f := open(t, asoftest.Account{Until: today.Add(2 * day), Mail: []asoftest.Mail{later, m}, Labels: []string{"Holiday"}})
	answer := func(id string) string {
		status, out := f.call(t, today, "GET", gmailURL+"messages?labelIds="+id, "")
		raw, _ := json.Marshal(out)
		return strconv.Itoa(status) + strings.ReplaceAll(string(raw), id, "<id>")
	}
	equal(t, "answer", answer("Label_1"), answer("Label_9"))
	equal(t, "search", f.get(t, today, gmailURL+"messages?q=label:holiday"), f.get(t, today, gmailURL+"messages?q=label:nothing"))
	equal(t, "when it exists", f.find(t, today.Add(2*day), "label:holiday"), []string{later.ID})
}

func TestDraftsAreNeverSeen(t *testing.T) {
	draft := message(today.Add(-hour), 1, 1, asoftest.Owner, "Re: Trip", "I have not decided", "DRAFT")
	f := open(t, asoftest.Account{Until: today.Add(day), Mail: []asoftest.Mail{draft}})
	equal(t, "listing", f.find(t, today, ""), nil)
	equal(t, "search", f.find(t, today, "decided in:drafts"), nil)
	if status, _ := f.call(t, today, "GET", gmailURL+"threads/"+draft.Thread, ""); status != 404 {
		t.Error(status)
	}
}

func (f *fixture) labels(t *testing.T, now time.Time, m asoftest.Mail) string {
	t.Helper()
	return strings.Join(func() (all []string) {
		for _, l := range f.get(t, now, gmailURL+"messages/"+m.ID+"?format=minimal")["labelIds"].([]any) {
			all = append(all, l.(string))
		}
		return all
	}(), " ")
}

func (f *fixture) unknown(now time.Time) []string { return f.Summary(now).Unknown }

func TestLabelsAreThoseOfTheTime(t *testing.T) {
	began := today.Add(-2 * day)
	// Before Gmail's record begins: one answered, one filed, one left alone.
	answered := message(today.Add(-9*day), 1, 1, "bob@example.com", "Trip", "When?", "INBOX")
	mine := message(today.Add(-8*day), 2, 1, asoftest.Owner, "Re: Trip", "In May", "SENT")
	filed := message(today.Add(-9*day), 3, 3, "bank@example.com", "Statement", "March", "Label_1", "CATEGORY_UPDATES")
	untouched := message(today.Add(-9*day), 4, 4, "news@example.com", "News", "None", "INBOX", "UNREAD")
	// In the record: read and filed between two arrivals. The copy is newer.
	first := message(began, 5, 5, "a@example.com", "One", "one", "INBOX", "UNREAD")
	read := message(today, 6, 6, "b@example.com", "Two", "two", "Label_1")
	read.History = 104
	last := message(today.Add(4*hour), 7, 7, "c@example.com", "Three", "three", "INBOX", "UNREAD")
	added := func(id string, m asoftest.Mail) string {
		return `{"id":"` + id + `","messagesAdded":[{"message":{"id":"` + m.ID + `","threadId":"x","labelIds":["INBOX","UNREAD"]}}]}`
	}
	gone := asoftest.ID(today.Add(6*hour), 8)
	f := open(t, asoftest.Account{Until: today.Add(2 * day), Mail: []asoftest.Mail{answered, mine, filed, untouched, first, read, last}, Labels: []string{"Bank/Old papers", "Unused"}, History: []string{
		added("101", first), added("102", read),
		`{"id":"103","labelsRemoved":[{"message":{"id":"` + read.ID + `"},"labelIds":["UNREAD"]}]}`,
		`{"id":"104","labelsRemoved":[{"message":{"id":"` + read.ID + `"},"labelIds":["INBOX"]}],"labelsAdded":[{"message":{"id":"` + read.ID + `"},"labelIds":["Label_1"]}]}`,
		added("105", last),
		`{"id":"106","labelsRemoved":[{"message":{"id":"` + last.ID + `"},"labelIds":["UNREAD"]}]}`,
		`{"id":"107","messagesAdded":[{"message":{"id":"` + gone + `","labelIds":["INBOX"]}}]}`,
		`{"id":"108","labelsAdded":[{"message":{"id":"` + gone + `"},"labelIds":["TRASH"]}]}`,
	}})
	early, now := today.Add(-9*day+hour), today.Add(5*hour)

	equal(t, "new", f.labels(t, early, answered), "INBOX UNREAD")
	equal(t, "answered", f.labels(t, today.Add(-8*day), answered), "INBOX")
	equal(t, "not filed yet, as far as anybody knows", f.labels(t, early, filed), "CATEGORY_UPDATES INBOX UNREAD")
	equal(t, "filed", f.labels(t, today, filed), "CATEGORY_UPDATES Label_1")
	equal(t, "unknown early", f.unknown(early), []string{filed.ID, answered.ID})
	equal(t, "known since the record begins", f.unknown(began), []string{})

	// The change came after one arrival and before the next.
	equal(t, "just arrived", f.labels(t, today, read), "INBOX UNREAD")
	equal(t, "perhaps read", f.labels(t, today.Add(hour), read), "INBOX UNREAD")
	equal(t, "perhaps read", f.unknown(today.Add(hour)), []string{read.ID})
	equal(t, "read", f.labels(t, today.Add(4*hour), read), "Label_1")
	equal(t, "read later than the copy of it", f.labels(t, now.Add(20*hour), last), "INBOX")

	equal(t, "unread now", f.find(t, today, "is:unread in:inbox"), []string{read.ID, first.ID, untouched.ID})
	equal(t, "unread later", f.find(t, now, "is:unread"), []string{last.ID, first.ID, untouched.ID})
	equal(t, "by label", f.find(t, now, "label:bank-old-papers"), []string{read.ID, filed.ID})
	equal(t, "without an own label", f.find(t, now, "has:nouserlabels -is:unread"), []string{mine.ID, answered.ID})
	equal(t, "by parameter", ids(f.get(t, now, gmailURL+"messages?labelIds=INBOX&labelIds=UNREAD"), "messages"), []string{last.ID, first.ID, untouched.ID})
	equal(t, "no questions to Google", f.google.Searches, nil)

	// A label exists once something carries it.
	names := func(now time.Time) int { return len(f.get(t, now, gmailURL+"labels")["labels"].([]any)) }
	equal(t, "own labels", names(now)-names(early), 1)

	equal(t, "mail binned since", f.Summary(today.Add(7*hour)).Binned, []binned{{gone, today.Add(6 * hour).UnixMilli(), today.Add(2 * day).UnixMilli()}})
	history := f.get(t, today.Add(4*hour), gmailURL+"history?startHistoryId=102")
	equal(t, "history", []any{history["historyId"], len(history["history"].([]any))}, []any{"105", 3})
	equal(t, "history then", f.get(t, today, gmailURL+"history?startHistoryId=101")["historyId"], "102")
	equal(t, "number of the last change", f.get(t, today, gmailURL+"profile")["historyId"], "102")
	equal(t, "only labels", len(f.get(t, now, gmailURL+"history?startHistoryId=100&historyTypes=labelRemoved")["history"].([]any)), 2)
	if status, _ := f.call(t, now, "GET", gmailURL+"history?startHistoryId=5", ""); status != 404 {
		t.Error("Gmail remembers too much")
	}
}

func TestSearchesMeanWhatTheyMeantThen(t *testing.T) {
	report := message(today.Add(-20*day), 1, 1, "Bob <bob@example.com>", "Report", "numbers for spring", "INBOX")
	draftless := message(today.Add(-5*day), 2, 2, "Bob <bob@example.com>", "Party", "bring numbers", "INBOX", "UNREAD")
	recent := message(today.Add(-2*hour), 3, 3, "Eve <eve@example.com>", "Report", "numbers again", "INBOX", "UNREAD")
	future := message(today.Add(2*day), 4, 4, "Eve <eve@example.com>", "Report", "numbers for good", "INBOX", "UNREAD")
	ancient := message(today.Add(-900*day), 5, 5, "Bob <bob@example.com>", "Report", "numbers of old", "INBOX", "UNREAD")
	older := message(today.Add(-1000*day), 6, 5, "Bob <bob@example.com>", "Reports", "numbers of old times", "INBOX")
	ancient.Older, older.Older = true, true
	account := asoftest.Account{Until: today.Add(5 * day), Mail: []asoftest.Mail{future, recent, draftless, report, ancient, older},
		History: []string{`{"id":"40","messagesAdded":[{"message":{"id":"` + report.ID + `"}}]}`}} // So its labels are known.
	f := open(t, account)
	for _, test := range []struct {
		search string
		want   []string
	}{
		{"numbers newer_than:7d", []string{recent.ID, draftless.ID}},
		{"numbers older_than:7d newer_than:1y", []string{report.ID}},
		{"numbers after:2021/3/5 before:2021/3/10", []string{draftless.ID}},
		{"numbers after:2021/3/5", []string{recent.ID, draftless.ID}},
		{"from:bob numbers newer_than:1m", []string{draftless.ID, report.ID}},
		{"from:bob OR from:eve newer_than:1d", []string{recent.ID}},
		{"{from:eve is:read} newer_than:1y", []string{recent.ID, report.ID}},
		{"newer_than:1y -from:bob", []string{recent.ID}},
		{"report -from:bob newer_than:1y", []string{recent.ID}},
		{"newer_than:1y (is:unread from:bob)", []string{draftless.ID}},
		{"newer_than:1y -(is:unread from:bob)", []string{recent.ID, report.ID}},
		{"from:bob report", []string{report.ID, ancient.ID, older.ID}},
		{"from:bob report is:unread", []string{ancient.ID}},
		{"before:2019/1/1", []string{ancient.ID, older.ID}},
		{"older_than:930d", []string{older.ID}},
		{"in:snoozed", nil},
		{"in:trash", nil},
	} {
		equal(t, test.search, f.find(t, today, test.search), test.want)
	}
	for _, search := range f.google.Searches {
		if strings.Contains(search, "newer_than") || strings.Contains(search, "older_than") {
			t.Errorf("Google was asked %q, which means something else today", search)
		}
	}
	if notes := f.lines(t, "unavailable"); !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, "snoozed") }) || !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, "in the bin") }) {
		t.Error("nobody is told what the copy could not answer", notes)
	}

	// Of older mail the text comes from Google, once.
	asked := len(f.google.Calls)
	for range 2 {
		thread := f.get(t, today, gmailURL+"threads/"+ancient.Thread+"?format=metadata&metadataHeaders=subject")
		headers := thread["messages"].([]any)[0].(map[string]any)["payload"].(map[string]any)["headers"]
		equal(t, "headers", headers, []any{map[string]any{"name": "Subject", "value": "Reports"}})
	}
	equal(t, "requests for two messages", len(f.google.Calls)-asked, 2)
	if status, _ := f.call(t, today, "GET", gmailURL+"messages/"+report.ID+"/attachments/a1", ""); status != 200 {
		t.Error("no attachment")
	}

	// Another simulation of the same copy asks nothing again. A newer copy does.
	asked = len(f.google.Calls)
	f.Gate = f.again(t, account.Save(t))
	equal(t, "stored", f.find(t, today.Add(3*day), "from:bob report"), []string{report.ID, ancient.ID, older.ID})
	equal(t, "requests", len(f.google.Calls)-asked, 0)
	account.Until = time.Now().Add(100 * 365 * day)
	f.Gate = f.again(t, account.Save(t))
	f.find(t, today, "from:bob report")
	if len(f.google.Calls) == asked {
		t.Error("an answer from before the copy was used for it")
	}
}

func TestPagesOfOldMail(t *testing.T) {
	a := asoftest.Account{Until: today, Mail: []asoftest.Mail{message(today.Add(-day), 1, 1, "bob@example.com", "New", "x")}}
	want := []string{a.Mail[0].ID}
	for i := range 5 {
		m := message(today.Add(-time.Duration(800+i)*day), i, 10+i/2, "bob@example.com", "Old", "x")
		m.Older = true
		a.Mail, want = append(a.Mail, m), append(want, m.ID)
	}
	f := open(t, a)
	for _, search := range []string{"", "from:bob"} {
		for _, list := range []string{"messages", "threads"} {
			got, token := []string{}, ""
			for {
				page := f.get(t, today, gmailURL+list+"?maxResults=2&q="+search+"&pageToken="+token)
				got = append(got, ids(page, list)...)
				if page["nextPageToken"] == nil {
					break
				}
				token = page["nextPageToken"].(string)
			}
			if list == "messages" {
				equal(t, search, got, want)
			} else {
				equal(t, search+" threads", len(got), 4)
			}
		}
	}
	if status, _ := f.call(t, today, "GET", gmailURL+"messages?pageToken=bm9uZQ", ""); status != 400 {
		t.Error("an unknown page exists", status)
	}
	if out := f.get(t, today, gmailURL+"labels/INBOX"); out["messagesTotal"] != nil {
		t.Error("a number that nobody can know", out)
	}
}

func TestPartsOfAnAnswer(t *testing.T) {
	m := message(today.Add(-day), 1, 1, "bob@example.com", "New", "x", "INBOX")
	f := open(t, asoftest.Account{Until: today, Mail: []asoftest.Mail{m}})
	equal(t, "list", f.get(t, today, gmailURL+"messages?fields=messages/id,nextPageToken"), map[string]any{"messages": []any{map[string]string{"id": m.ID}}})
	equal(t, "message", f.get(t, today, gmailURL+"messages/"+m.ID+"?fields=id,payload(mimeType,body/data)"), map[string]any{"id": m.ID, "payload": map[string]any{"mimeType": "text/plain", "body": map[string]string{"data": "eA"}}})
	for _, address := range []string{"messages?fields=messages(id", "messages?speed=2", "messages?maxResults=x"} {
		if status, _ := f.call(t, today, "GET", gmailURL+address, ""); status != 400 {
			t.Error(address, status)
		}
	}
}

// Kami itself refuses changes. If one got through, Google still would not see it.
func TestNothingButQuestionsReachGoogle(t *testing.T) {
	m := message(today.Add(-day), 1, 1, "bob@example.com", "New", "x", "INBOX")
	f := open(t, asoftest.Account{Until: today, Mail: []asoftest.Mail{m}})
	for _, change := range [][3]string{
		{"POST", gmailURL + "messages/send", `{"raw":"SGk"}`}, {"POST", gmailURL + "drafts", `{}`}, {"PUT", gmailURL + "drafts/1", `{}`}, {"POST", gmailURL + "messages/" + m.ID + "/modify", `{"removeLabelIds":["UNREAD"]}`},
		{"POST", gmailURL + "messages/" + m.ID + "/trash", ""}, {"DELETE", gmailURL + "messages/" + m.ID, ""}, {"PATCH", gmailURL + "labels/INBOX", `{}`}, {"POST", "https://www.googleapis.com/batch/gmail/v1", "x"},
		{"POST", calendarURL + "calendars/primary/events", `{}`}, {"PATCH", calendarURL + "calendars/primary/events/e1", `{}`}, {"DELETE", calendarURL + "calendars/primary/events/e1", ""},
	} {
		if status, _ := f.call(t, today, change[0], change[1], change[2]); status != 403 {
			t.Errorf("%s %s answered %d", change[0], change[1], status)
		}
	}
	wanted := f.lines(t, "wanted")
	if len(wanted) != 11 || !strings.Contains(wanted[0], `SGk`) || !strings.Contains(wanted[0], "messages/send") {
		t.Error("not every wish is recorded", wanted)
	}
	for _, address := range []string{"https://www.googleapis.com/drive/v3/files", "https://docs.googleapis.com/v1/documents/1", gmailURL + "settings/vacation", calendarURL + "users/me/settings", "https://openidconnect.googleapis.com/v1/userinfo"} {
		if status, _ := f.call(t, today, "GET", address, ""); status != 403 {
			t.Errorf("%s answered %d", address, status)
		}
	}
	equal(t, "notes", len(f.lines(t, "unavailable")), 5)
	if status, _ := f.call(t, today, "GET", "https://gmail.googleapis.com/gmail/v1/users/eve@example.com/messages", ""); status != 403 {
		t.Error("another account answered", status)
	}
	equal(t, "calls", f.google.Calls, nil)
}

func TestTheGateWaitsWhenGoogleIsBusy(t *testing.T) {
	m := message(today.Add(-day), 1, 1, "bob@example.com", "New", "x", "INBOX")
	f := open(t, asoftest.Account{Until: today, Mail: []asoftest.Mail{m}})
	f.google.Refuse = []int{429}
	equal(t, "found in the end", f.find(t, today, "from:bob"), []string{m.ID})
	f.google.Refuse = []int{404}
	if status, _ := f.call(t, today, "GET", gmailURL+"messages?q=nothing", ""); status != 404 || len(f.lines(t, "unavailable")) != 1 {
		t.Error("the run looks as if Google had answered", status, f.lines(t, "unavailable"))
	}
	f.google.Broken = errors.New("no route to host")
	defer clock.Start(today)()
	r, _ := http.NewRequestWithContext(t.Context(), "GET", gmailURL+"messages?q=unreachable", nil)
	if _, err := f.RoundTrip(r); err == nil || len(f.lines(t, "unavailable")) != 2 || !strings.Contains(f.lines(t, "unavailable")[1], "no route to host") {
		t.Error("the run looks as if Google had answered", err, f.lines(t, "unavailable"))
	}
	r, _ = http.NewRequestWithContext(t.Context(), "POST", "https://oauth2.googleapis.com/token", strings.NewReader("grant_type=refresh_token"))
	if _, err := f.RoundTrip(r); err == nil || len(f.lines(t, "unavailable")) != 3 {
		t.Error("nobody is told that the sign-in could not be renewed", err)
	}
	f.google.Broken = nil
}

func TestARefusedSignInReachesKami(t *testing.T) {
	f := open(t, asoftest.Account{Until: today, Mail: []asoftest.Mail{message(today.Add(-day), 1, 1, "bob@example.com", "New", "x", "INBOX")}})
	f.google.Refuse = []int{401}
	if status, _ := f.call(t, today, "GET", gmailURL+"messages?q=other", ""); status != 401 {
		t.Error("a refused sign-in must reach Kami, which renews it", status)
	}
}

func TestASignInThatPermitsMoreIsNotUsed(t *testing.T) {
	const token = "https://oauth2.googleapis.com/token"
	for scope, allowed := range map[string]bool{
		"https://www.googleapis.com/auth/gmail.readonly https://www.googleapis.com/auth/calendar.readonly": true,
		"openid https://www.googleapis.com/auth/gmail.readonly":                                            true,
		"https://www.googleapis.com/auth/gmail.readonly https://www.googleapis.com/auth/gmail.modify":      false,
		"https://mail.google.com/": false,
		"":                         false,
	} {
		f := open(t, asoftest.Account{Until: today})
		f.google.Scope = scope
		if f.Checked() == nil {
			t.Error("checked before Google was asked")
		}
		status, out := f.call(t, today, "POST", token, "grant_type=refresh_token")
		after, _ := f.call(t, today, "GET", gmailURL+"messages", "")
		if (status == 200) != allowed || (out["access_token"] != nil) != allowed || (after == 200) != allowed || (f.Checked() == nil) != allowed {
			t.Errorf("%q: %d %v %d %v", scope, status, out, after, f.Checked())
		}
	}
}
