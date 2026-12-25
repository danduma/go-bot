//go:build sim

package asof

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

// archive is the saved account, which sim/kamisim/private.py has prepared from
// the copy that sim/save_google.py made. Many Hosts read one file at once and
// none changes it. Times are Unix milliseconds, as Gmail gives them.
type archive struct {
	db    *sql.DB
	owner string
	// until is when the copy was made. Nothing is known about later times.
	until int64
	// window is when the oldest whole message was stored. Of older ones only
	// the ids are saved.
	window int64
	// began is when Gmail's record of changes begins, and first its number.
	began int64
	first uint64

	mail    []*mail // whole messages, newest first
	old     []*mail // the others, newest first
	byID    map[string]*mail
	threads map[string][]*mail // oldest first
	history []change
	binned  []binned
	labels  []label

	calendars []calendar
	events    []*event
	moments   []int64 // when something arrived or a calendar changed, in order
}

type mail struct {
	id, thread string
	// stored is when Gmail stored the message, which its id says. Gmail sorts
	// by it and means it with after: and before:. The date that it shows is the
	// sender's: mail that was held up on its way has an earlier one.
	stored int64
	// arrived is when the owner could see it, which can be a little later.
	arrived int64
	saved   bool
	history uint64
	states  []state
}

// state is what a message's labels were from a time on.
type state struct {
	from int64
	// after is the last moment at which the change had certainly not happened.
	// Gmail says in which order things happened, but not when.
	after   int64
	labels  []string
	history uint64
	known   bool
	deleted bool
}

type label struct {
	id, name string
	system   bool
	body     map[string]any
}

// binned is mail that was in the account and that the copy does not hold.
type binned struct {
	ID      string `json:"id"`
	Arrived int64  `json:"arrived"`
	Gone    int64  `json:"gone"`
}

// change is one entry of Gmail's history.
type change struct {
	id        uint64
	after, at int64
	raw       historyRecord
}

type historyRecord struct {
	ID       string          `json:"id"`
	Added    []historyChange `json:"messagesAdded"`
	Deleted  []historyChange `json:"messagesDeleted"`
	Labelled []historyChange `json:"labelsAdded"`
	Stripped []historyChange `json:"labelsRemoved"`
}

type historyChange struct {
	Message struct {
		ID     string   `json:"id"`
		Thread string   `json:"threadId"`
		Labels []string `json:"labelIds"`
	} `json:"message"`
	Labels []string `json:"labelIds"`
}

func openArchive(path string) (*archive, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return nil, err
	}
	a := &archive{db: db, byID: map[string]*mail{}, threads: map[string][]*mail{}}
	if err := errors.Join(a.readAbout(), a.readMail(), a.readHistory(), a.readLabels(), a.readCalendars()); err != nil {
		return nil, errors.Join(fmt.Errorf("read the saved account: %w", err), db.Close())
	}
	a.listMoments()
	return a, nil
}

// rows calls each for every row. The archive is small enough to be read whole,
// except for the text of its messages.
func (a *archive) rows(query string, each func(scan func(...any) error) error) error {
	rows, err := a.db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := each(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (a *archive) readAbout() error {
	about := map[string]string{}
	err := a.rows("SELECT key, value FROM about", func(scan func(...any) error) error {
		var key, value string
		err := scan(&key, &value)
		about[key] = value
		return err
	})
	if err != nil {
		return err
	}
	a.owner = about["owner"]
	if a.until, err = strconv.ParseInt(about["until"], 10, 64); err == nil && a.owner == "" {
		err = errors.New("it does not say whose it is")
	}
	return err
}

// made is the time in a Gmail id.
func made(id string) int64 {
	n, err := strconv.ParseUint(id, 16, 64)
	if err != nil {
		return 0
	}
	return int64(n >> 20)
}

func (a *archive) readMail() error {
	a.window = a.until
	err := a.rows("SELECT id, thread, date, labels, history FROM mail", func(scan func(...any) error) error {
		m := &mail{}
		var date sql.NullInt64
		var labels, history sql.NullString
		if err := scan(&m.id, &m.thread, &date, &labels, &history); err != nil {
			return err
		}
		m.stored = made(m.id)
		m.arrived = m.stored
		if m.saved = date.Valid; !m.saved {
			a.old = append(a.old, m)
		} else {
			var now []string
			var err error
			if err = json.Unmarshal([]byte(labels.String), &now); err == nil {
				m.history, err = strconv.ParseUint(history.String, 10, 64)
			}
			if err != nil {
				return err
			}
			// The labels at the time of the copy, until readHistory knows better.
			m.states = []state{{labels: now}}
			// A saved internalDate can be later than the time in the id,
			// for received mail as well as mail the owner sent.
			m.arrived = max(m.stored, date.Int64)
			a.window = min(a.window, m.stored)
			a.mail = append(a.mail, m)
		}
		a.byID[m.id] = m
		a.threads[m.thread] = append(a.threads[m.thread], m)
		return nil
	})
	newest := func(x, y *mail) int {
		return cmp.Or(cmp.Compare(y.stored, x.stored), strings.Compare(y.id, x.id))
	}
	slices.SortFunc(a.mail, newest)
	slices.SortFunc(a.old, newest)
	for _, thread := range a.threads {
		slices.SortFunc(thread, func(x, y *mail) int { return newest(y, x) })
	}
	missing := 0
	for _, m := range a.old {
		if m.stored >= a.window && m.stored <= a.until {
			missing++
		}
	}
	if err == nil && missing > 0 {
		err = fmt.Errorf("the text of %d message(s) is missing; finish the copy with save_google.py", missing)
	}
	return err
}

func (a *archive) readHistory() error {
	err := a.rows("SELECT body FROM history ORDER BY id", func(scan func(...any) error) error {
		var body string
		var c change
		if err := scan(&body); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(body), &c.raw); err != nil {
			return err
		}
		var err error
		c.id, err = strconv.ParseUint(c.raw.ID, 10, 64)
		a.history = append(a.history, c)
		return err
	})
	if err != nil {
		return err
	}
	a.dateHistory()
	steps := map[string][]change{}
	for _, c := range a.history {
		for _, list := range [][]historyChange{c.raw.Deleted, c.raw.Labelled, c.raw.Stripped} {
			for _, each := range list {
				id := each.Message.ID
				if known := steps[id]; len(known) == 0 || known[len(known)-1].id != c.id {
					steps[id] = append(known, c)
				}
			}
		}
	}
	for _, m := range a.mail {
		m.timeline(steps[m.id], a.began)
	}
	for _, m := range a.mail {
		a.readByAnswering(m)
	}
	a.findBinned(steps)
	return nil
}

// dateHistory finds out when each change happened. Only the arrival of a
// message has a time. Anything else happened after the arrival before it, and
// counts from the one after it, so that it is never seen too early.
func (a *archive) dateHistory() {
	a.began = a.until
	last := int64(0)
	for i := range a.history {
		c := &a.history[i]
		c.after = last
		for _, added := range c.raw.Added {
			last = max(last, made(added.Message.ID))
			c.at = last
			if m := a.byID[added.Message.ID]; m != nil {
				m.arrived = max(m.arrived, last) // Gmail held it back until after the one before.
			}
		}
		if c.at > 0 && a.began == a.until {
			a.began = c.at
		}
	}
	next := a.until
	for i := len(a.history) - 1; i >= 0; i-- {
		if c := &a.history[i]; c.at == 0 {
			c.at = next
		} else {
			next, c.after = c.at, c.at
		}
	}
	if len(a.history) > 0 {
		a.first = a.history[0].id
		return
	}
	for _, m := range a.mail {
		a.first = max(a.first, m.history+1)
	}
}

func with(labels, more []string) []string {
	out := slices.Concat(labels, more)
	slices.Sort(out)
	return slices.Compact(out)
}

func without(labels, fewer []string) []string {
	return slices.DeleteFunc(slices.Clone(labels), func(l string) bool { return slices.Contains(fewer, l) })
}

func (c change) of(id string) (added, removed []string, deleted bool) {
	collect := func(list []historyChange) (out []string) {
		for _, each := range list {
			if each.Message.ID == id {
				out = append(out, each.Labels...)
			}
		}
		return out
	}
	deleted = slices.ContainsFunc(c.raw.Deleted, func(d historyChange) bool { return d.Message.ID == id })
	return collect(c.raw.Labelled), collect(c.raw.Stripped), deleted
}

// timeline works out the labels at every time from those in the copy and from
// what Gmail recorded since.
func (m *mail) timeline(steps []change, began int64) {
	labels := with(m.states[0].labels, nil)
	for _, step := range slices.Backward(steps) {
		if step.id <= m.history { // The copy was made after it.
			added, removed, _ := step.of(m.id)
			labels = with(without(labels, added), removed)
		}
	}
	unchanged := min(m.history, m.firstChange(steps)-1)
	m.states = []state{{from: m.arrived, after: m.arrived, labels: labels, history: unchanged, known: true}}
	if asNew := arrivalLabels(labels); m.arrived < began && !slices.Equal(asNew, labels) {
		// Something happened to it before the record begins.
		m.states = []state{{from: m.arrived, after: m.arrived, labels: asNew, history: unchanged},
			{from: began, after: began, labels: labels, history: unchanged, known: true}}
	}
	for _, step := range steps {
		added, removed, deleted := step.of(m.id)
		labels = with(without(labels, removed), added)
		m.states = append(m.states, state{from: max(step.at, m.arrived), after: max(step.after, m.arrived), labels: labels, history: step.id, known: true, deleted: deleted})
	}
}

func (m *mail) firstChange(steps []change) uint64 {
	if len(steps) == 0 {
		return m.history + 1
	}
	return steps[0].id
}

// arrivalLabels are those that Gmail itself gives a new message.
func arrivalLabels(labels []string) []string {
	if slices.Contains(labels, "SENT") || slices.Contains(labels, "DRAFT") {
		return labels // The owner wrote it, so there is nothing to read or file.
	}
	kept := slices.DeleteFunc(slices.Clone(labels), func(l string) bool { return l != "IMPORTANT" && !strings.HasPrefix(l, "CATEGORY_") })
	return with(kept, []string{"INBOX", "UNREAD"})
}

// readByAnswering marks a message as read from the owner's answer on, where
// nothing better is known.
func (a *archive) readByAnswering(m *mail) {
	if m.states[0].known {
		return
	}
	for _, answer := range a.threads[m.thread] {
		if answer.saved && answer.arrived > m.arrived && answer.arrived < a.began && slices.Contains(answer.states[0].labels, "SENT") {
			read := m.states[0]
			read.from, read.after, read.labels = answer.arrived, m.arrived, without(read.labels, []string{"UNREAD"})
			m.states = slices.Insert(m.states, 1, read)
			return
		}
	}
}

func (a *archive) findBinned(steps map[string][]change) {
	seen := map[string]bool{}
	note := func(id string, labels []string) {
		if m := a.byID[id]; m != nil || seen[id] || slices.Contains(labels, "DRAFT") || slices.Contains(labels, "SPAM") {
			return
		}
		seen[id] = true
		gone := a.until
		for _, step := range slices.Backward(steps[id]) {
			if added, _, deleted := step.of(id); deleted || slices.Contains(added, "TRASH") {
				gone = step.at
			}
		}
		a.binned = append(a.binned, binned{ID: id, Arrived: made(id), Gone: gone})
	}
	// A draft is replaced by a new message at every change of its text.
	drafts := map[string]bool{}
	for _, c := range a.history {
		for _, added := range c.raw.Added {
			drafts[added.Message.ID] = slices.Contains(added.Message.Labels, "DRAFT") || slices.Contains(added.Message.Labels, "SPAM")
		}
	}
	for _, c := range a.history {
		for _, list := range [][]historyChange{c.raw.Added, c.raw.Deleted, c.raw.Labelled} {
			for _, each := range list {
				if !drafts[each.Message.ID] {
					note(each.Message.ID, each.Message.Labels)
				}
			}
		}
	}
}

// at returns the state of a saved message, or false if nobody could see it.
func (m *mail) at(now int64) (s state, visible bool) {
	if now < m.arrived {
		return s, false
	}
	for _, next := range m.states {
		if next.from <= now {
			s = next
		} else if next.after < now {
			s.known = false // The change may have happened already.
		}
	}
	return s, !s.deleted && !slices.Contains(s.labels, "DRAFT")
}

func (a *archive) readLabels() error {
	type entry struct {
		at   float64
		body string
	}
	var newest entry
	err := a.rows("SELECT at, body FROM labels", func(scan func(...any) error) error {
		var e entry
		err := scan(&e.at, &e.body)
		if e.at >= newest.at {
			newest = e
		}
		return err
	})
	if err != nil {
		return err
	}
	var saved struct{ Labels []map[string]any }
	if newest.body != "" {
		if err := json.Unmarshal([]byte(newest.body), &saved); err != nil {
			return err
		}
	}
	for _, body := range saved.Labels {
		id, _ := body["id"].(string)
		name, _ := body["name"].(string)
		a.labels = append(a.labels, label{id: id, name: name, system: body["type"] == "system", body: body})
	}
	return nil
}

// labelsAt lists the labels that existed. Gmail does not say when the owner
// made one, so it exists from the first message that is seen to carry it.
func (a *archive) labelsAt(now int64) []label {
	used := map[string]bool{}
	for _, m := range a.mail {
		if s, visible := m.at(now); visible {
			for _, l := range s.labels {
				used[l] = true
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(a.labels), func(l label) bool { return !l.system && !used[l.id] })
}

// body returns a saved message without its labels and history number.
func (a *archive) body(id string) (map[string]json.RawMessage, error) {
	var packed []byte
	if err := a.db.QueryRow("SELECT body FROM mail WHERE id=?", id).Scan(&packed); err != nil {
		return nil, err
	}
	return unpack(packed)
}

func unpack(packed []byte) (map[string]json.RawMessage, error) {
	reader, err := zlib.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	return out, json.Unmarshal(raw, &out)
}

func (a *archive) listMoments() {
	moments := map[int64]bool{}
	for _, m := range a.mail {
		if _, visible := m.at(a.until); visible || len(m.states) > 1 {
			moments[m.arrived] = true
		}
	}
	for _, e := range a.events {
		moments[e.created] = true
		for _, v := range e.versions {
			moments[v.from] = true
		}
		for _, i := range e.instances {
			moments[i.updated] = true
		}
	}
	a.moments = slices.Sorted(maps.Keys(moments))
}

// next returns the first moment after now at which a sync finds something new,
// and the end of the archive after the last.
func (a *archive) next(now int64) int64 {
	i, _ := slices.BinarySearch(a.moments, now+1)
	if i < len(a.moments) && a.moments[i] <= a.until {
		return a.moments[i]
	}
	return a.until + 1
}
