package connectors

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"kami/harness/clock"
	"kami/harness/memory"
	"kami/thirdparty/accounts"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS connections (id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS syncs (
	connection TEXT NOT NULL, source TEXT NOT NULL, finished INTEGER NOT NULL DEFAULT 0, run INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (connection, source));
CREATE TABLE IF NOT EXISTS docs (
	id INTEGER PRIMARY KEY, connection TEXT NOT NULL, source TEXT NOT NULL, item TEXT NOT NULL, version TEXT NOT NULL,
	title TEXT NOT NULL, author TEXT NOT NULL, url TEXT NOT NULL, at INTEGER NOT NULL, body TEXT NOT NULL, seen INTEGER NOT NULL,
	news_at INTEGER NOT NULL DEFAULT 0, edited INTEGER NOT NULL DEFAULT 0, series TEXT NOT NULL DEFAULT '',
	ends INTEGER NOT NULL DEFAULT 0, whole_day INTEGER NOT NULL DEFAULT 0, free INTEGER NOT NULL DEFAULT 0,
	UNIQUE (connection, source, item));
CREATE TABLE IF NOT EXISTS observed (
 connection TEXT NOT NULL, source TEXT NOT NULL, item TEXT NOT NULL, version TEXT NOT NULL,
 title TEXT NOT NULL, author TEXT NOT NULL, at INTEGER NOT NULL, edited INTEGER NOT NULL, series TEXT NOT NULL,
 since INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(connection,source,item));
CREATE TABLE IF NOT EXISTS pending (
 id INTEGER PRIMARY KEY, connection TEXT NOT NULL, data TEXT NOT NULL, report TEXT NOT NULL DEFAULT '');
CREATE VIRTUAL TABLE IF NOT EXISTS docs_fts USING fts5(title, author, body, content='docs', content_rowid='id', tokenize='unicode61 remove_diacritics 2');
CREATE TRIGGER IF NOT EXISTS docs_added AFTER INSERT ON docs BEGIN
	INSERT INTO docs_fts(rowid, title, author, body) VALUES (new.id, new.title, new.author, new.body); END;
CREATE TRIGGER IF NOT EXISTS docs_removed AFTER DELETE ON docs BEGIN
	INSERT INTO docs_fts(docs_fts, rowid, title, author, body) VALUES ('delete', old.id, old.title, old.author, old.body); END;
CREATE TRIGGER IF NOT EXISTS docs_changed AFTER UPDATE OF title, author, body ON docs BEGIN
	INSERT INTO docs_fts(docs_fts, rowid, title, author, body) VALUES ('delete', old.id, old.title, old.author, old.body);
	INSERT INTO docs_fts(rowid, title, author, body) VALUES (new.id, new.title, new.author, new.body); END;
`

// maxBody bounds the indexed characters of one item.
const maxBody = 200_000

type store struct{ db *sql.DB }

func openStore(path string) (*store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// The index holds mail and documents, so only the owner may read it.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	// Notify is memory-only. A report not yet taken by the durable inbox retries.
	if _, err := db.Exec("UPDATE pending SET report=''"); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &store{db}, nil
}

func (s *store) connections() ([]Connection, error) {
	rows, err := s.db.Query("SELECT data FROM connections ORDER BY json_extract(data,'$.createdAt'), id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		var raw string
		var c Connection
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *store) connection(id string) (Connection, error) {
	var raw string
	var c Connection
	err := s.db.QueryRow("SELECT data FROM connections WHERE id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal([]byte(raw), &c)
}

func (s *store) add(c Connection) error {
	raw, _ := json.Marshal(c)
	_, err := s.db.Exec("INSERT INTO connections(id,data) VALUES(?,?)", c.ID, string(raw))
	return err
}

// update changes a connection that still exists.
func (s *store) update(id string, change func(*Connection) error) (Connection, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Connection{}, err
	}
	defer tx.Rollback()
	var raw string
	var c Connection
	if err := tx.QueryRow("SELECT data FROM connections WHERE id=?", id).Scan(&raw); errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	} else if err != nil {
		return c, err
	}
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return c, err
	}
	if err := change(&c); err != nil {
		return c, err
	}
	next, _ := json.Marshal(c)
	if _, err := tx.Exec("UPDATE connections SET data=? WHERE id=?", string(next), id); err != nil {
		return c, err
	}
	return c, tx.Commit()
}

func (s *store) remove(id string) error {
	return errors.Join(s.forget(id, nil), s.exec("DELETE FROM connections WHERE id=?", id))
}

func (s *store) exec(query string, args ...any) error {
	_, err := s.db.Exec(query, args...)
	return err
}

// forget deletes what was indexed of every source that is not in keep.
func (s *store) forget(id string, keep []string) error {
	marks, args := "''", []any{id}
	for _, source := range keep {
		marks, args = marks+",?", append(args, source)
	}
	return errors.Join(s.exec("DELETE FROM docs WHERE connection=? AND source NOT IN ("+marks+")", args...),
		s.exec("DELETE FROM syncs WHERE connection=? AND source NOT IN ("+marks+")", args...),
		s.exec("DELETE FROM observed WHERE connection=? AND source NOT IN ("+marks+")", args...),
		s.exec("DELETE FROM pending WHERE connection=? AND json_extract(data,'$.source') NOT IN ("+marks+")", args...))
}

// unchanged marks an item as still present and reports whether its text is
// already indexed.
func (s *store) unchanged(connection, source string, item accounts.Item, run int64) (bool, error) {
	if item.Version == "" {
		return false, nil
	}
	r, err := s.db.Exec("UPDATE docs SET seen=? WHERE connection=? AND source=? AND item=? AND version=?", run, connection, source, item.ID, item.Version)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

func nanos(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixNano()
}

func (s *store) put(connection, source string, item accounts.Item, run int64) error {
	unix := func(at time.Time) int64 {
		if at.IsZero() {
			return 0
		}
		return at.Unix()
	}
	_, err := s.db.Exec(`INSERT INTO docs(connection,source,item,version,title,author,url,at,body,seen,ends,whole_day,free,news_at,edited,series) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(connection,source,item) DO UPDATE SET version=excluded.version,title=excluded.title,author=excluded.author,url=excluded.url,at=excluded.at,body=excluded.body,seen=excluded.seen,ends=excluded.ends,whole_day=excluded.whole_day,free=excluded.free,news_at=excluded.news_at,edited=excluded.edited,series=excluded.series`,
		connection, source, item.ID, item.Version, clip(clean(item.Title), 500), clip(clean(item.Author), 300), item.URL, unix(item.At), clip(clean(item.Text), maxBody), run, unix(item.Ends), item.WholeDay, item.Free, nanos(item.At), nanos(item.Edited), item.Series)
	return err
}

// events lists the calendar entries that may be on between two times. A zero end asks
// for all from the start on.
func (s *store) events(ctx context.Context, connections []string, from, to time.Time) ([]memory.Event, error) {
	if len(connections) == 0 {
		return nil, nil
	}
	// A whole day is stored as one of UTC, and begins up to 14 hours away from there.
	// An entry without an end lasts for a day at most.
	first, last := from.AddDate(0, 0, -2).Unix(), int64(math.MaxInt64)
	if !to.IsZero() {
		last = to.Add(14 * time.Hour).Unix()
	}
	args := []any{}
	for _, c := range connections {
		args = append(args, c)
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(connections)), ",")
	rows, err := s.db.QueryContext(ctx, "SELECT item,title,at,ends,whole_day,free FROM docs WHERE connection IN ("+marks+") AND source='calendar' AND at<>0 AND at<=? AND max(at,ends)>=? ORDER BY at,item", append(args, last, first)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memory.Event
	for rows.Next() {
		var e memory.Event
		var at, ends int64
		if err := rows.Scan(&e.Item, &e.Title, &at, &ends, &e.WholeDay, &e.Free); err != nil {
			return nil, err
		}
		e.Starts = time.Unix(at, 0).UTC()
		if ends != 0 {
			e.Ends = time.Unix(ends, 0).UTC()
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func clean(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\x00", ""))
}

// finish records a sync. After a complete listing, items it did not mention
// are gone from the account and leave the index too.
func (s *store) finish(connection, source string, run int64, failure string) error {
	var err error
	if failure == "" {
		err = s.exec("DELETE FROM docs WHERE connection=? AND source=? AND seen<>?", connection, source, run)
	}
	return errors.Join(err, s.exec(`INSERT INTO syncs(connection,source,finished,error) VALUES(?,?,?,?)
		ON CONFLICT(connection,source) DO UPDATE SET finished=CASE WHEN excluded.error='' THEN excluded.finished ELSE finished END, error=excluded.error`, connection, source, clock.Now().Unix(), failure))
}

type Indexed struct {
	Source string    `json:"source"`
	Items  int       `json:"items"`
	At     time.Time `json:"at,omitzero"`
	Error  string    `json:"error,omitempty"`
}

func (s *store) indexed(connection string) ([]Indexed, error) {
	rows, err := s.db.Query(`SELECT y.source, y.finished, y.error, (SELECT count(*) FROM docs d WHERE d.connection=y.connection AND d.source=y.source) FROM syncs y WHERE y.connection=? ORDER BY y.source`, connection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Indexed{}
	for rows.Next() {
		var row Indexed
		var at int64
		if err := rows.Scan(&row.Source, &at, &row.Error, &row.Items); err != nil {
			return nil, err
		}
		if at > 0 {
			row.At = time.Unix(at, 0).UTC()
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

type Query struct {
	Text        string
	Connections []string
	Source      string
	After       time.Time
	Before      time.Time
	Limit       int
}

type Hit struct {
	ID         int64  `json:"id"`
	Connection string `json:"connection"`
	Source     string `json:"source"`
	Title      string `json:"title"`
	Author     string `json:"author,omitempty"`
	Date       string `json:"date,omitempty"`
	URL        string `json:"url,omitempty"`
	Excerpt    string `json:"excerpt"`
}

// terms turns what someone typed into words to find. Quoted text stays one
// phrase.
func terms(text string) []string {
	out := []string{}
	for i, part := range strings.Split(text, `"`) {
		words := []string{part}
		if i%2 == 0 {
			words = strings.Fields(part)
		}
		for _, word := range words {
			if strings.IndexFunc(word, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) >= 0 {
				out = append(out, strings.TrimSpace(word))
			}
		}
	}
	return out
}

// unspaced finds scripts whose words the index cannot separate.
func unspaced(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
	}) >= 0
}

func (s *store) search(ctx context.Context, q Query) ([]Hit, error) {
	if len(q.Connections) == 0 {
		return []Hit{}, nil
	}
	words := terms(q.Text)
	from, order, excerpt := "docs d", "d.at DESC", "substr(d.body,1,300)"
	where, args := []string{}, []any{}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(q.Connections)), ",")
	where = append(where, "d.connection IN ("+marks+")")
	for _, c := range q.Connections {
		args = append(args, c)
	}
	if q.Source != "" {
		where, args = append(where, "d.source=?"), append(args, q.Source)
	}
	if !q.After.IsZero() {
		where, args = append(where, "d.at>=?"), append(args, q.After.Unix())
	}
	if !q.Before.IsZero() {
		where, args = append(where, "d.at<?"), append(args, q.Before.Unix())
	}
	run := func(join string) ([]Hit, error) {
		from, order, excerpt, where, args := from, order, excerpt, append([]string{}, where...), append([]any{}, args...)
		if len(words) > 0 && !unspaced(q.Text) {
			quoted := []string{}
			for i, word := range words {
				word = `"` + word + `"`
				if i == len(words)-1 && !strings.HasSuffix(strings.TrimSpace(q.Text), `"`) {
					word += "*"
				}
				quoted = append(quoted, word)
			}
			from = "docs_fts JOIN docs d ON d.id=docs_fts.rowid"
			where, args = append(where, "docs_fts MATCH ?"), append(args, strings.Join(quoted, join))
			order = "bm25(docs_fts, 6.0, 3.0, 1.0)"
			excerpt = "snippet(docs_fts, 2, '', '', ' … ', 40)"
		} else if len(words) > 0 {
			for _, word := range words {
				where, args = append(where, "(instr(d.title,?) OR instr(d.body,?))"), append(args, word, word)
			}
			excerpt = "substr(d.body, max(1, instr(d.body,?)-60), 300)"
			args = append([]any{words[0]}, args...)
		}
		rows, err := s.db.QueryContext(ctx, "SELECT d.id,d.connection,d.source,d.title,d.author,d.at,d.url,"+excerpt+" FROM "+from+" WHERE "+strings.Join(where, " AND ")+" ORDER BY "+order+" LIMIT ?", append(args, q.Limit)...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []Hit{}
		for rows.Next() {
			var h Hit
			var at int64
			if err := rows.Scan(&h.ID, &h.Connection, &h.Source, &h.Title, &h.Author, &at, &h.URL, &h.Excerpt); err != nil {
				return nil, err
			}
			h.Date, h.Excerpt = date(at), strings.Join(strings.Fields(h.Excerpt), " ")
			out = append(out, h)
		}
		return out, rows.Err()
	}
	out, err := run(" AND ")
	if err == nil && len(out) == 0 && len(words) > 1 && !unspaced(q.Text) {
		// Nothing has every word. The best partial matches still help.
		out, err = run(" OR ")
	}
	return out, err
}

func date(at int64) string {
	if at == 0 {
		return ""
	}
	return time.Unix(at, 0).UTC().Format("2006-01-02 15:04 UTC")
}

// read returns one indexed item, if it belongs to one of connections.
func (s *store) read(id int64, connections []string) (Hit, error) {
	var h Hit
	var at int64
	err := s.db.QueryRow("SELECT id,connection,source,title,author,at,url,body FROM docs WHERE id=?", id).Scan(&h.ID, &h.Connection, &h.Source, &h.Title, &h.Author, &at, &h.URL, &h.Excerpt)
	if errors.Is(err, sql.ErrNoRows) {
		return h, fmt.Errorf("%w: search again, because this item changed or was removed", ErrNotFound)
	}
	if err != nil {
		return h, err
	}
	for _, c := range connections {
		if c == h.Connection {
			h.Date = date(at)
			return h, nil
		}
	}
	return Hit{}, ErrNotFound
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	if r := []rune(text); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return text
}
