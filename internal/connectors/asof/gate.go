//go:build sim

// Package asof stands between Kami and Google in a simulation. It answers with
// the owner's mail and calendar as they were at the simulated time, and nobody
// can change the account through it.
//
// Its answers come from a saved copy. Google itself is asked only for what the
// copy cannot know and what never changes: which messages contain some words,
// and messages that are older than the copy. Those answers are stored, so each
// question is asked once for all simulations.
package asof

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kami/harness/clock"
)

const (
	tokenHost    = "oauth2.googleapis.com"
	mailHost     = "gmail.googleapis.com"
	calendarHost = "www.googleapis.com"
)

// harmless are the permissions that a run may have.
var harmless = []string{"openid", "email", "profile",
	"https://www.googleapis.com/auth/userinfo.email", "https://www.googleapis.com/auth/userinfo.profile",
	"https://www.googleapis.com/auth/gmail.readonly", "https://www.googleapis.com/auth/calendar.readonly"}

type Options struct {
	// Archive is the saved account. It is only read.
	Archive string
	// Stored is a folder for Google's own answers, shared by all simulations.
	Stored string
	// Notes gets a line for each thing that Kami wanted to change and for each
	// question that the saved copy could not answer.
	Notes string
	// Google is how the real one is reached.
	Google http.RoundTripper
}

type Gate struct {
	archive *archive
	stored  *sql.DB
	google  http.RoundTripper

	// asking lets one question at a time go to Google, so that its limits hold.
	asking sync.Mutex
	asked  time.Time
	pace   time.Duration

	mu      sync.Mutex
	notes   *os.File
	noted   map[string]bool
	refused string // why this sign-in may not be used
	checked bool   // its permissions are known to be harmless
	secrets []string
}

func Open(o Options) (*Gate, error) {
	a, err := openArchive(o.Archive)
	if err != nil {
		return nil, err
	}
	g := &Gate{archive: a, google: o.Google, noted: map[string]bool{},
		// A little under 100 a minute, which is what the quota allows for whole messages.
		pace: 650 * time.Millisecond}
	g.stored, err = sql.Open("sqlite", "file:"+filepath.Join(o.Stored, "google.sqlite")+"?_pragma=busy_timeout(20000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err == nil {
		g.stored.SetMaxOpenConns(1)
		_, err = g.stored.Exec(`CREATE TABLE IF NOT EXISTS searches(query TEXT PRIMARY KEY, made INTEGER NOT NULL, ids TEXT NOT NULL, next TEXT NOT NULL);
			CREATE TABLE IF NOT EXISTS answers(path TEXT PRIMARY KEY, body BLOB NOT NULL);`)
	}
	if err == nil {
		g.notes, err = os.OpenFile(o.Notes, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open what Google has answered: %w", err), g.Close())
	}
	return g, nil
}

func (g *Gate) Close() error {
	err := g.archive.db.Close()
	if g.stored != nil {
		err = errors.Join(err, g.stored.Close())
	}
	if g.notes != nil {
		err = errors.Join(err, g.notes.Close())
	}
	return err
}

// Owner is the address of the saved account.
func (g *Gate) Owner() string { return g.archive.owner }

// Next is the first moment after now at which there is something new.
func (g *Gate) Next(now time.Time) time.Time { return time.UnixMilli(g.archive.next(now.UnixMilli())) }

// Checked reports whether Google has said that this sign-in can only read.
func (g *Gate) Checked() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.refused == "" && !g.checked {
		return errors.New("Google has not said what this sign-in permits")
	}
	if g.refused != "" {
		return errors.New(g.refused)
	}
	return nil
}

// Summary is what whoever scores a run has to know about this moment.
type Summary struct {
	Until time.Time `json:"until"`
	// Mail counts the whole messages that can be seen. For those in Unknown
	// nobody can say whether the owner had read or filed them.
	Mail    int      `json:"mail"`
	Unknown []string `json:"unknown"`
	// Binned is mail that was there and is not in the saved copy.
	Binned []binned `json:"binned"`
	// Changed are calendar entries that exist and are left out, because only a
	// later version of them or of their dates is known.
	Changed []string `json:"changed"`
	// Deleted are entries that are shown as they were when they were deleted.
	Deleted []string `json:"deleted"`
}

func (g *Gate) Summary(at time.Time) Summary {
	now, a := at.UnixMilli(), g.archive
	s := Summary{Until: time.UnixMilli(a.until).UTC(), Unknown: []string{}, Binned: []binned{}, Changed: []string{}, Deleted: []string{}}
	for _, m := range a.mail {
		if state, visible := m.at(now); visible {
			s.Mail++
			if !state.known {
				s.Unknown = append(s.Unknown, m.id)
			}
		}
	}
	for _, b := range a.binned {
		if b.Arrived <= now {
			s.Binned = append(s.Binned, b)
		}
	}
	for _, e := range a.events {
		v, seen := e.at(now)
		if seen == hidden || seen == shown && e.datesUnknown(v) {
			s.Changed = append(s.Changed, e.id)
		} else if seen == deletedLater {
			s.Deleted = append(s.Deleted, e.id)
		}
	}
	return s
}

// note writes a line for whoever reads the run afterwards. Without it a run
// would look better than it was, so a failure to write must not pass silently.
func (g *Gate) note(kind string, more map[string]any) {
	line := map[string]any{"at": clock.Now().UTC().Format(time.RFC3339Nano), "kind": kind}
	for name, value := range more {
		line[name] = value
	}
	raw, err := json.Marshal(line)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.noted[string(raw)] {
		return
	}
	g.noted[string(raw)] = true
	if err == nil {
		_, err = g.notes.Write(append(raw, '\n'))
	}
	if err != nil {
		slog.Error("record what the saved account could not do", "error", err)
		g.refused = "a note about this run could not be written: " + err.Error()
	}
}

// Wanted records a change that Kami tried to make.
func (g *Gate) Wanted(request map[string]any) { g.note("wanted", request) }

// ---- answering

// question is one request that Kami sent to Google.
type question struct {
	ctx           context.Context
	method        string
	path          []string // decoded
	query         url.Values
	authorization string
	body          []byte
	now           int64
	address       string // for notes
}

// refusal is an answer of Google's that is not what was asked for.
type refusal struct {
	status  int
	message string
	header  http.Header
}

func (r *refusal) Error() string { return strconv.Itoa(r.status) + " " + r.message }

var (
	errMissing = &refusal{status: 404, message: "Requested entity was not found."}
	errScope   = &refusal{status: 403, message: "Request had insufficient authentication scopes."}
)

func invalid(text string) error { return &refusal{status: 400, message: text} }

func (g *Gate) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		var err error
		body, err = io.ReadAll(r.Body)
		if err = errors.Join(err, r.Body.Close()); err != nil {
			return nil, err
		}
	}
	if r.URL.Scheme == "https" && r.URL.Host == tokenHost && r.URL.Path == "/token" && r.Method == http.MethodPost {
		return g.renew(r, body)
	}
	value, err := g.answer(r, body)
	status, header := 200, http.Header{"Content-Type": {"application/json; charset=UTF-8"}}
	var refused *refusal
	switch {
	case errors.As(err, &refused):
		status = refused.status
		if after := refused.header.Get("Retry-After"); after != "" {
			header.Set("Retry-After", after)
		}
		value = map[string]any{"error": map[string]any{"code": status, "message": refused.message}}
	case err != nil:
		return nil, err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if r.Method == http.MethodHead {
		raw = nil
	}
	return respond(r, status, header, raw), nil
}

func respond(r *http.Request, status int, header http.Header, body []byte) *http.Response {
	return &http.Response{Status: strconv.Itoa(status) + " " + http.StatusText(status), StatusCode: status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: header, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: r}
}

// renew passes a request for a new access token on to Google. The answer says
// what the sign-in permits, and with more than reading it is not used at all.
func (g *Gate) renew(r *http.Request, body []byte) (*http.Response, error) {
	if form, err := url.ParseQuery(string(body)); err == nil {
		g.remember(form.Get("client_secret"), form.Get("refresh_token"))
	}
	next := r.Clone(r.Context())
	next.Body = io.NopCloser(bytes.NewReader(body))
	res, err := g.google.RoundTrip(next)
	if err != nil {
		g.note("unavailable", map[string]any{"method": r.Method, "url": r.URL.String(), "why": "the sign-in could not be renewed: " + err.Error()})
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err = errors.Join(err, res.Body.Close()); err != nil {
		return nil, err
	}
	if res.StatusCode == 200 {
		var granted struct {
			Scope   string `json:"scope"`
			Access  string `json:"access_token"`
			Refresh string `json:"refresh_token"`
			ID      string `json:"id_token"`
		}
		problem := ""
		if err := json.Unmarshal(raw, &granted); err != nil || granted.Scope == "" {
			problem = "Google did not say what this sign-in permits"
		}
		g.remember(granted.Access, granted.Refresh, granted.ID)
		for _, scope := range strings.Fields(granted.Scope) {
			if !slices.Contains(harmless, scope) {
				problem = "this sign-in permits more than reading mail and calendar: " + scope
			}
		}
		g.mu.Lock()
		g.checked = true
		if problem != "" {
			g.refused = problem
		}
		g.mu.Unlock()
		if problem != "" {
			// Without the token nothing can be done with the sign-in.
			raw, _ = json.Marshal(map[string]string{"error": "access_denied", "error_description": problem})
			return respond(r, 403, http.Header{"Content-Type": {"application/json"}}, raw), nil
		}
	}
	return respond(r, res.StatusCode, res.Header, raw), nil
}

// remember keeps what the sign-in consists of. A Host renews it at each start,
// before anything else happens, so nothing of it stays unknown.
func (g *Gate) remember(secrets ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, secret := range secrets {
		if secret != "" && !slices.Contains(g.secrets, secret) {
			g.secrets = append(g.secrets, secret)
		}
	}
}

// Secrets are the parts of the sign-in that no model may see.
func (g *Gate) Secrets() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.secrets)
}

func (g *Gate) answer(r *http.Request, body []byte) (any, error) {
	g.mu.Lock()
	refused := g.refused
	g.mu.Unlock()
	if refused != "" {
		return nil, &refusal{status: 403, message: refused}
	}
	q := &question{ctx: r.Context(), method: r.Method, query: r.URL.Query(), authorization: r.Header.Get("Authorization"), body: body, now: clock.Now().UnixMilli(), address: r.URL.String()}
	if q.now > g.archive.until {
		return nil, &refusal{status: 403, message: "the saved account ends at " + time.UnixMilli(g.archive.until).UTC().Format(time.RFC3339) + ", so nobody knows what it holds now"}
	}
	for _, part := range strings.Split(strings.Trim(r.URL.EscapedPath(), "/"), "/") {
		name, err := url.PathUnescape(part)
		if err != nil {
			return nil, invalid("the address is not valid")
		}
		q.path = append(q.path, name)
	}
	begins := func(parts ...string) bool {
		return len(q.path) > len(parts) && slices.Equal(q.path[:len(parts)], parts)
	}
	calendar := r.URL.Host == calendarHost && begins("calendar", "v3")
	if calendar && q.method == http.MethodPost && strings.EqualFold(strings.Join(q.path[2:], "/"), "freeBusy") {
		return g.freeBusy(q)
	}
	if q.method != http.MethodGet && q.method != http.MethodHead {
		// Kami refuses changes before they get here. This is the second lock.
		g.Wanted(map[string]any{"method": q.method, "url": q.address, "body": string(body)})
		return nil, errScope
	}
	var value any
	var err error
	switch {
	case (r.URL.Host == mailHost || r.URL.Host == calendarHost) && begins("gmail", "v1", "users"):
		if q.path[3] != "me" && !strings.EqualFold(q.path[3], g.archive.owner) {
			return nil, &refusal{status: 403, message: "Delegation denied for " + q.path[3]}
		}
		q.path = q.path[4:]
		value, err = g.gmail(q)
	case calendar:
		q.path = q.path[2:]
		value, err = g.calendar(q)
	default:
		return nil, g.unavailable(q, "this simulation has only mail and calendar", errScope)
	}
	if err != nil {
		return nil, err
	}
	fields := q.query.Get("fields")
	if fields == "" {
		return value, nil
	}
	m, err := parseMask(fields)
	if err != nil {
		return nil, invalid("Invalid field selection " + fields)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var plain any
	if err := json.Unmarshal(raw, &plain); err != nil {
		return nil, err
	}
	return m.apply(plain), nil
}

// unavailable notes a question that the real account would have answered.
func (g *Gate) unavailable(q *question, why string, err error) error {
	g.note("unavailable", map[string]any{"method": q.method, "url": q.address, "why": why})
	return err
}

// knows refuses parameters that this program does not know: an answer that
// silently leaves one out would be wrong.
func (g *Gate) knows(q *question, names ...string) error {
	for name := range q.query {
		if !slices.Contains(names, name) && !slices.Contains([]string{"fields", "alt", "prettyPrint", "key", "quotaUser", "userIp", "$.xgafv", "access_token"}, name) {
			return g.unavailable(q, "the parameter "+name+" is not simulated", invalid("Unknown name \""+name+"\": Cannot bind query parameter."))
		}
	}
	return nil
}

func (q *question) number(name string, fallback, most int) (int, error) {
	text := q.query.Get(name)
	if text == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 0 {
		return 0, invalid("Invalid value at '" + name + "'")
	}
	if n == 0 {
		return fallback, nil
	}
	return min(n, most), nil
}

func (q *question) yes(name string) bool { return strings.EqualFold(q.query.Get(name), "true") }

// ---- Google itself

// ask gets one answer from Google, with the sign-in of the question. It waits
// when Google asks to slow down, because a run must not depend on how busy
// others keep the account.
func (g *Gate) ask(q *question, address string, query url.Values) ([]byte, error) {
	raw, err := g.attempt(q, address, query)
	var refused *refusal
	if err != nil && !(errors.As(err, &refused) && refused.status == http.StatusUnauthorized) { // Kami renews the sign-in and asks again.
		return nil, g.unavailable(q, "Google did not answer: "+err.Error(), err)
	}
	return raw, err
}

func (g *Gate) attempt(q *question, address string, query url.Values) ([]byte, error) {
	g.asking.Lock()
	defer g.asking.Unlock()
	pause := func(d time.Duration) error {
		select {
		case <-q.ctx.Done():
			return q.ctx.Err()
		case <-time.After(d):
			return nil
		}
	}
	for attempt := 0; ; attempt++ {
		if err := pause(time.Until(g.asked.Add(g.pace))); err != nil {
			return nil, err
		}
		r, err := http.NewRequestWithContext(q.ctx, http.MethodGet, address+"?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		r.Header.Set("Authorization", q.authorization)
		r.Header.Set("Accept", "application/json")
		res, err := g.google.RoundTrip(r)
		g.asked = time.Now()
		if err != nil {
			return nil, err
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		if err = errors.Join(err, res.Body.Close()); err != nil {
			return nil, err
		}
		if res.StatusCode == 200 {
			g.note("asked", map[string]any{"url": r.URL.String()})
			return raw, nil
		}
		busy := res.StatusCode == 429 || res.StatusCode >= 500 || res.StatusCode == 403 && bytes.Contains(raw, []byte("ateLimitExceeded"))
		if !busy || attempt == 6 {
			var said struct{ Error struct{ Message string } }
			_ = json.Unmarshal(raw, &said)
			return nil, &refusal{status: res.StatusCode, message: said.Error.Message, header: res.Header}
		}
		if err := pause(time.Duration(1<<attempt) * time.Second); err != nil {
			return nil, err
		}
	}
}

// once is ask for an answer that never changes.
func (g *Gate) once(q *question, address string, query url.Values) ([]byte, error) {
	key := address + "?" + query.Encode()
	var raw []byte
	err := g.stored.QueryRowContext(q.ctx, "SELECT body FROM answers WHERE path=?", key).Scan(&raw)
	if !errors.Is(err, sql.ErrNoRows) {
		return raw, err
	}
	if raw, err = g.ask(q, address, query); err == nil {
		_, err = g.stored.ExecContext(q.ctx, "INSERT OR REPLACE INTO answers(path, body) VALUES(?,?)", key, raw)
	}
	return raw, err
}

// search returns the ids that Gmail finds, newest first: at least want of them
// if there are so many, and all if want is zero. next is empty when there are
// no more. Words mean the same tomorrow, but mail that has arrived since the
// answer was stored is not in it, so an answer must be newer than the archive.
// It includes the bin and spam, because the owner may have put something there
// after the simulated moment. The caller leaves out what was there already.
func (g *Gate) search(q *question, text string, want int) (ids []string, more bool, err error) {
	query := url.Values{"q": {text}, "includeSpamTrash": {"true"}, "maxResults": {"500"}}
	key := query.Encode()
	var made int64
	var list, next string
	err = g.stored.QueryRowContext(q.ctx, "SELECT made, ids, next FROM searches WHERE query=?", key).Scan(&made, &list, &next)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	ids = strings.Fields(list)
	complete := err == nil && made >= g.archive.until
	if !complete {
		ids, next = nil, ""
	}
	for (!complete || next != "") && (want == 0 || len(ids) < want) {
		if next != "" {
			query.Set("pageToken", next)
		}
		raw, err := g.ask(q, "https://"+mailHost+"/gmail/v1/users/me/messages", query)
		if err != nil {
			return nil, false, err
		}
		var page struct {
			Messages []struct{ ID, ThreadID string }
			Next     string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, false, err
		}
		for _, m := range page.Messages {
			ids = append(ids, m.ID)
		}
		if !complete {
			made, complete = time.Now().UnixMilli(), true
		}
		next = page.Next
		if _, err := g.stored.ExecContext(q.ctx, "INSERT OR REPLACE INTO searches(query, made, ids, next) VALUES(?,?,?,?)", key, made, strings.Join(ids, " "), next); err != nil {
			return nil, false, err
		}
	}
	return ids, next != "", nil
}
