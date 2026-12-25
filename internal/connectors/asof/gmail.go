//go:build sim

package asof

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const messagesAPI = "https://" + mailHost + "/gmail/v1/users/me/messages"

func (g *Gate) gmail(q *question) (any, error) {
	id := ""
	if len(q.path) > 1 {
		id = q.path[1]
	}
	switch {
	case len(q.path) == 1 && q.path[0] == "profile":
		return g.profile(q)
	case len(q.path) == 1 && q.path[0] == "labels":
		return g.listLabels(q)
	case len(q.path) == 2 && q.path[0] == "labels":
		return g.label(q, id)
	case len(q.path) == 1 && q.path[0] == "messages":
		return g.listMessages(q)
	case len(q.path) == 2 && q.path[0] == "messages":
		return g.oneMessage(q, id)
	case len(q.path) == 4 && q.path[0] == "messages" && q.path[2] == "attachments":
		return g.attachment(q, id, q.path[3])
	case len(q.path) == 1 && q.path[0] == "threads":
		return g.listThreads(q)
	case len(q.path) == 2 && q.path[0] == "threads":
		return g.thread(q, id)
	case len(q.path) == 1 && q.path[0] == "history":
		return g.listHistory(q)
	case len(q.path) == 1 && q.path[0] == "drafts":
		return map[string]any{"resultSizeEstimate": 0}, nil // A draft has no past.
	case len(q.path) == 2 && q.path[0] == "drafts":
		return nil, errMissing
	}
	return nil, g.unavailable(q, "the saved copy does not have it", errScope)
}

// seen calls each for every whole message that can be seen, newest first.
func (g *Gate) seen(now int64, each func(*mail, state)) {
	for _, m := range g.archive.mail {
		if s, visible := m.at(now); visible {
			each(m, s)
		}
	}
}

// olderThan lists the messages from before the window. What has happened to
// them since is not known.
func (g *Gate) olderThan(now int64) []*mail {
	i := slices.IndexFunc(g.archive.old, func(m *mail) bool { return m.stored <= now && m.stored < g.archive.window })
	if i < 0 {
		return nil
	}
	return g.archive.old[i:]
}

func binnedOrSpam(s state) bool {
	return slices.Contains(s.labels, "TRASH") || slices.Contains(s.labels, "SPAM")
}

func (g *Gate) profile(q *question) (any, error) {
	if err := g.knows(q); err != nil {
		return nil, err
	}
	threads, count, history := map[string]bool{}, 0, uint64(0)
	add := func(m *mail) { threads[m.thread], count = true, count+1 }
	g.seen(q.now, func(m *mail, s state) { add(m); history = max(history, g.number(s, q.now)) })
	for _, m := range g.olderThan(q.now) {
		add(m)
	}
	history = max(history, g.lastChange(q.now))
	return map[string]any{"emailAddress": g.archive.owner, "messagesTotal": count, "threadsTotal": len(threads), "historyId": strconv.FormatUint(history, 10)}, nil
}

// number is the history number of a state. The copy may only have a later one,
// from a change that Gmail does not describe. Then it is that of the last
// change of anything.
func (g *Gate) number(s state, now int64) uint64 {
	if s.history < g.archive.first {
		return s.history
	}
	return min(s.history, max(g.lastChange(now), g.archive.first-1))
}

func (g *Gate) lastChange(now int64) uint64 {
	// Both the numbers and the times of the changes only grow.
	i, _ := slices.BinarySearchFunc(g.archive.history, now+1, func(c change, at int64) int { return cmp.Compare(c.at, at) })
	if i == 0 {
		return 0
	}
	return g.archive.history[i-1].id
}

// ---- labels

func (g *Gate) listLabels(q *question) (any, error) {
	if err := g.knows(q); err != nil {
		return nil, err
	}
	out := []any{}
	for _, l := range g.archive.labelsAt(q.now) {
		out = append(out, l.body)
	}
	return map[string]any{"labels": out}, nil
}

func (g *Gate) label(q *question, id string) (any, error) {
	if err := g.knows(q); err != nil {
		return nil, err
	}
	labels := g.archive.labelsAt(q.now)
	i := slices.IndexFunc(labels, func(l label) bool { return l.id == id })
	if i < 0 {
		return nil, errMissing
	}
	out := maps.Clone(labels[i].body)
	if len(g.olderThan(q.now)) > 0 {
		// The labels of older mail are not saved. A missing number is better
		// than a wrong one.
		_ = g.unavailable(q, "how many messages a label has is not known, because the copy lacks the labels of older mail", nil)
		return out, nil
	}
	type count struct{ messages, threads int }
	var all, unread count
	threads := map[string]bool{} // and whether one of its messages is unread
	g.seen(q.now, func(m *mail, s state) {
		if !slices.Contains(s.labels, id) {
			return
		}
		all.messages++
		isUnread := slices.Contains(s.labels, "UNREAD")
		if isUnread {
			unread.messages++
		}
		threads[m.thread] = threads[m.thread] || isUnread
	})
	for _, isUnread := range threads {
		all.threads++
		if isUnread {
			unread.threads++
		}
	}
	out["messagesTotal"], out["messagesUnread"] = all.messages, unread.messages
	out["threadsTotal"], out["threadsUnread"] = all.threads, unread.threads
	return out, nil
}

// ---- lists and searches

// finding is the result of a search, newest first.
type finding struct {
	mail []*mail
	// extend looks for more in the oldest mail until there are want messages.
	// It is nil when there are no more.
	extend func(want int) error
	// reached is the time down to which mail is complete.
	reached int64
	// lazy says that nobody has counted all that there is.
	lazy bool
}

func (g *Gate) find(q *question) (*finding, error) {
	labels := g.archive.labelsAt(q.now)
	asked := allOf{parseSearch(q.query.Get("q"), labels)}
	for _, id := range q.query["labelIds"] {
		i := slices.IndexFunc(labels, func(l label) bool { return l.id == id })
		if i < 0 {
			return nil, invalid("Invalid label: " + id)
		}
		typed := "label:" + labelName(labels[i].name)
		if category, ok := strings.CutPrefix(id, "CATEGORY_"); ok {
			typed = "category:" + strings.ToLower(category)
		}
		asked = append(asked, labelled{id, typed})
	}
	if !q.yes("includeSpamTrash") {
		for _, id := range []string{"TRASH", "SPAM"} {
			if !mentions(asked, id) {
				asked = append(asked, not{labelled{id, "in:" + strings.ToLower(id)}})
			}
		}
	}
	for _, id := range []string{"TRASH", "SPAM"} {
		if looksFor(asked, id) {
			_ = g.unavailable(q, "mail in the bin and in spam is not in the saved copy", nil)
		}
	}
	ask := func(_ context.Context, words string) (map[string]bool, error) {
		ids, _, err := g.search(q, "("+words+") after:"+strconv.FormatInt(g.archive.window/1000-1, 10), 0)
		found := map[string]bool{}
		for _, id := range ids {
			found[id] = true
		}
		return found, err
	}
	matches, err := compile(q.ctx, asked, q.now, ask, func(text string) {
		_ = g.unavailable(q, text+" is not known for a time in the past", nil)
	})
	if err != nil {
		return nil, err
	}
	out := &finding{reached: g.archive.window}
	g.seen(q.now, func(m *mail, s state) {
		if matches(m, s) {
			out.mail = append(out.mail, m)
		}
	})
	older := g.olderThan(q.now)
	if len(older) == 0 || earliest(asked, q.now) >= g.archive.window {
		return out, nil
	}
	recent := len(out.mail)
	if !needsGoogle(asked) {
		out.extend = func(int) error {
			for _, m := range older {
				if matches(m, state{}) {
					out.mail = append(out.mail, m)
				}
			}
			out.extend = nil
			return nil
		}
		return out, nil
	}
	// Gmail answers with the labels of today, which is the best that is known
	// about mail of this age.
	text := strings.TrimSpace(written(asked, q.now) + " before:" + strconv.FormatInt(g.archive.window/1000, 10))
	reach := 0
	out.lazy = true
	out.extend = func(want int) error {
		reach = max(want-recent, reach+1)
		ids, more, err := g.search(q, text, reach)
		if err != nil {
			return err
		}
		reach = len(ids)
		out.mail = out.mail[:recent]
		for _, id := range ids {
			// One that is not in the list of all ids was in the bin at the time
			// of the copy, or has come out of it since.
			m := g.archive.byID[id]
			if m != nil && !m.saved && g.visible(m, q.now) {
				out.mail = append(out.mail, m)
			}
			out.reached = made(id)
		}
		if !more {
			out.extend = nil
		}
		return nil
	}
	return out, nil
}

// looksFor says that a search wants messages with a label, not those without.
func looksFor(t term, id string) bool {
	in := func(each term) bool { return looksFor(each, id) }
	switch t := t.(type) {
	case labelled:
		return t.id == id
	case allOf:
		return slices.ContainsFunc(t, in)
	case anyOf:
		return slices.ContainsFunc(t, in)
	}
	return false
}

// rows are the lines of a list. Gmail puts a thread where the oldest of its
// messages stands that was found. While more may come from the oldest mail, the
// rows end before the first thread that could move down.
func (g *Gate) rows(f *finding, threads bool, now int64) []*mail {
	if !threads {
		return f.mail
	}
	oldest := map[string]*mail{}
	for _, m := range f.mail {
		oldest[m.thread] = m
	}
	rows := []*mail{}
	for _, m := range f.mail {
		if oldest[m.thread] != m {
			continue
		}
		if first := g.inThread(m.thread, now)[0]; f.extend != nil && first.stored < f.reached && first != m {
			break
		}
		rows = append(rows, m)
	}
	return rows
}

// page cuts one page out of a result. A page token is the key of the last row
// before the page, so mail that arrives in between moves nothing.
func (g *Gate) page(q *question, f *finding, threads bool) (rows []*mail, total int, next string, err error) {
	key := func(m *mail) string {
		if threads {
			return m.thread
		}
		return m.id
	}
	size, err := q.number("maxResults", 100, 500)
	if err != nil {
		return nil, 0, "", err
	}
	last := ""
	if token := q.query.Get("pageToken"); token != "" {
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil {
			return nil, 0, "", invalid("Invalid pageToken")
		}
		last = string(raw)
	}
	for {
		rows = g.rows(f, threads, q.now)
		start := 1 + slices.IndexFunc(rows, func(m *mail) bool { return key(m) == last })
		found := last == "" || start > 0
		if f.extend != nil && (!found || len(rows) <= start+size) {
			if err := f.extend(len(f.mail) + size + 1); err != nil {
				return nil, 0, "", err
			}
			continue
		}
		if !found {
			return nil, 0, "", invalid("Invalid pageToken")
		}
		if total = len(rows); f.lazy {
			// How much was looked up before must not show.
			total = min(total, start+size+1)
		}
		rows = rows[start:]
		if len(rows) > size {
			rows = rows[:size]
			next = base64.RawURLEncoding.EncodeToString([]byte(key(rows[size-1])))
		}
		return rows, total, next, nil
	}
}

func listed(name string, items []any, total int, next string) map[string]any {
	out := map[string]any{"resultSizeEstimate": total}
	if len(items) > 0 {
		out[name] = items
	}
	if next != "" {
		out["nextPageToken"] = next
	}
	return out
}

func (g *Gate) listMessages(q *question) (any, error) {
	if err := g.knows(q, "q", "labelIds", "includeSpamTrash", "maxResults", "pageToken"); err != nil {
		return nil, err
	}
	f, err := g.find(q)
	if err != nil {
		return nil, err
	}
	rows, total, next, err := g.page(q, f, false)
	items := []any{}
	for _, m := range rows {
		items = append(items, map[string]any{"id": m.id, "threadId": m.thread})
	}
	return listed("messages", items, total, next), err
}

func (g *Gate) listThreads(q *question) (any, error) {
	if err := g.knows(q, "q", "labelIds", "includeSpamTrash", "maxResults", "pageToken"); err != nil {
		return nil, err
	}
	f, err := g.find(q)
	if err != nil {
		return nil, err
	}
	rows, total, next, err := g.page(q, f, true)
	if err != nil {
		return nil, err
	}
	items := []any{}
	for _, m := range rows {
		visible := g.inThread(m.thread, q.now)
		item := map[string]any{"id": m.thread, "snippet": "", "historyId": g.threadNumber(visible, q.now)}
		if last := visible[len(visible)-1]; last.saved {
			body, err := g.archive.body(last.id)
			if err != nil {
				return nil, err
			}
			item["snippet"] = body["snippet"]
		} else {
			_ = g.unavailable(q, "the first words of older mail are not in the list", nil)
		}
		items = append(items, item)
	}
	return listed("threads", items, total, next), nil
}

// ---- reading

func (g *Gate) inThread(id string, now int64) (out []*mail) {
	for _, m := range g.archive.threads[id] {
		if g.visible(m, now) {
			out = append(out, m)
		}
	}
	return out
}

func (g *Gate) visible(m *mail, now int64) bool {
	if m == nil || !m.saved {
		return m != nil && m.arrived <= now
	}
	_, visible := m.at(now)
	return visible
}

func (g *Gate) threadNumber(list []*mail, now int64) string {
	number := g.archive.first - 1
	for i, m := range list {
		if s, _ := m.at(now); m.saved && (i == 0 || g.number(s, now) > number) {
			number = g.number(s, now)
		}
	}
	return strconv.FormatUint(number, 10)
}

func (g *Gate) oneMessage(q *question, id string) (any, error) {
	if err := g.knows(q, "format", "metadataHeaders"); err != nil {
		return nil, err
	}
	m := g.archive.byID[id]
	if !g.visible(m, q.now) {
		return nil, errMissing
	}
	return g.message(q, m)
}

func (g *Gate) thread(q *question, id string) (any, error) {
	if err := g.knows(q, "format", "metadataHeaders"); err != nil {
		return nil, err
	}
	list := g.inThread(id, q.now)
	if len(list) == 0 {
		return nil, errMissing
	}
	messages := []any{}
	for _, m := range list {
		body, err := g.message(q, m)
		if err != nil {
			return nil, err
		}
		messages = append(messages, body)
	}
	return map[string]any{"id": id, "historyId": g.threadNumber(list, q.now), "messages": messages}, nil
}

// message returns a message as it was: its text never changes, its labels and
// its history number do.
func (g *Gate) message(q *question, m *mail) (map[string]json.RawMessage, error) {
	format := strings.ToLower(q.query.Get("format"))
	if format == "" {
		format = "full"
	}
	if !slices.Contains([]string{"full", "metadata", "minimal", "raw"}, format) {
		return nil, invalid("Invalid value at 'format'")
	}
	var body map[string]json.RawMessage
	var err error
	if m.saved && format != "raw" {
		body, err = g.archive.body(m.id)
	} else {
		kind := "full"
		if format == "raw" {
			kind = "raw"
		}
		var raw []byte
		if raw, err = g.once(q, messagesAPI+"/"+url.PathEscape(m.id), url.Values{"format": {kind}}); err == nil {
			err = json.Unmarshal(raw, &body)
		}
	}
	if err != nil {
		return nil, err
	}
	set := func(name string, value any) error {
		raw, err := json.Marshal(value)
		body[name] = raw
		return err
	}
	if m.saved {
		s, _ := m.at(q.now)
		err = errors.Join(set("labelIds", s.labels), set("historyId", strconv.FormatUint(g.number(s, q.now), 10)))
	} else {
		_ = g.unavailable(q, "the labels of this older message are those of today", nil)
		err = set("historyId", strconv.FormatUint(g.archive.first-1, 10))
	}
	if err != nil {
		return nil, err
	}
	switch format {
	case "minimal":
		delete(body, "payload")
	case "metadata":
		var payload struct {
			MIME    string `json:"mimeType"`
			Headers []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"headers"`
		}
		if err := json.Unmarshal(body["payload"], &payload); err != nil {
			return nil, err
		}
		if wanted := q.query["metadataHeaders"]; len(wanted) > 0 {
			payload.Headers = slices.DeleteFunc(payload.Headers, func(h struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			}) bool {
				return !slices.ContainsFunc(wanted, func(name string) bool { return strings.EqualFold(name, h.Name) })
			})
		}
		err = set("payload", payload)
	}
	return body, err
}

// attachment comes from Google, because the copy has none. The message it is
// part of never changes.
func (g *Gate) attachment(q *question, message, id string) (any, error) {
	if err := g.knows(q); err != nil {
		return nil, err
	}
	if !g.visible(g.archive.byID[message], q.now) {
		return nil, errMissing
	}
	raw, err := g.once(q, messagesAPI+"/"+url.PathEscape(message)+"/attachments/"+url.PathEscape(id), nil)
	return json.RawMessage(raw), err
}

func (g *Gate) listHistory(q *question) (any, error) {
	if err := g.knows(q, "startHistoryId", "historyTypes", "labelId", "maxResults", "pageToken"); err != nil {
		return nil, err
	}
	start, err := strconv.ParseUint(q.query.Get("startHistoryId"), 10, 64)
	if err != nil {
		return nil, invalid("Missing or invalid startHistoryId")
	}
	if start+1 < g.archive.first {
		return nil, errMissing // Gmail has forgotten what happened then.
	}
	if token := q.query.Get("pageToken"); token != "" {
		if start, err = strconv.ParseUint(token, 10, 64); err != nil {
			return nil, invalid("Invalid pageToken")
		}
	}
	size, err := q.number("maxResults", 100, 500)
	if err != nil {
		return nil, err
	}
	last := g.lastChange(q.now)
	out := map[string]any{"historyId": strconv.FormatUint(max(last, g.archive.first-1), 10)}
	records := []any{}
	for _, c := range g.archive.history {
		if c.id <= start || c.at > q.now {
			continue
		}
		record := g.historyAt(q, c)
		if record == nil {
			continue
		}
		if len(records) == size {
			out["nextPageToken"] = records[size-1].(map[string]any)["id"]
			break
		}
		records = append(records, record)
	}
	if len(records) > 0 {
		out["history"] = records
	}
	return out, nil
}

// historyAt leaves out messages that nobody can see and what was not asked for.
func (g *Gate) historyAt(q *question, c change) map[string]any {
	out, touched := map[string]any{"id": strconv.FormatUint(c.id, 10)}, []any{}
	types, only := q.query["historyTypes"], q.query.Get("labelId")
	for _, kind := range []struct {
		wanted, name string
		list         []historyChange
	}{{"messageAdded", "messagesAdded", c.raw.Added}, {"messageDeleted", "messagesDeleted", c.raw.Deleted}, {"labelAdded", "labelsAdded", c.raw.Labelled}, {"labelRemoved", "labelsRemoved", c.raw.Stripped}} {
		if len(types) > 0 && !slices.Contains(types, kind.wanted) {
			continue
		}
		changes := []any{}
		for _, each := range kind.list {
			m := g.archive.byID[each.Message.ID]
			if !g.visible(m, q.now) {
				continue
			}
			s, _ := m.at(q.now)
			if only != "" && !slices.Contains(s.labels, only) && !slices.Contains(each.Labels, only) {
				continue
			}
			short := map[string]any{"id": m.id, "threadId": m.thread}
			touched = append(touched, short)
			change := map[string]any{"message": map[string]any{"id": m.id, "threadId": m.thread, "labelIds": s.labels}}
			if len(each.Labels) > 0 {
				change["labelIds"] = each.Labels
			}
			changes = append(changes, change)
		}
		if len(changes) > 0 {
			out[kind.name] = changes
		}
	}
	if len(touched) == 0 {
		return nil
	}
	out["messages"] = touched
	return out
}
