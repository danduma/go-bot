package channels

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"kami/enginebridge"
	"kami/internal/durablefs"
	_ "modernc.org/sqlite"
)

// kept bounds the messages stored for one channel. Waiting ones always stay.
const kept = 1000

const schema = `
CREATE TABLE IF NOT EXISTS connections(id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS cursors(connection TEXT NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY(connection, key));
CREATE TABLE IF NOT EXISTS channels(id TEXT PRIMARY KEY, connection TEXT NOT NULL, chat TEXT NOT NULL, data TEXT NOT NULL,
 session TEXT NOT NULL DEFAULT '', run TEXT NOT NULL DEFAULT '', reset INTEGER NOT NULL DEFAULT 0, greeted INTEGER NOT NULL DEFAULT 0, UNIQUE(connection, chat));
CREATE TABLE IF NOT EXISTS messages(seq INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, channel TEXT NOT NULL, external TEXT NOT NULL, thread TEXT NOT NULL,
 reply_thread TEXT NOT NULL, sender_id TEXT NOT NULL, sender_name TEXT NOT NULL, role TEXT NOT NULL, text TEXT NOT NULL, files TEXT NOT NULL, at INTEGER NOT NULL,
 addressed INTEGER NOT NULL, known INTEGER NOT NULL DEFAULT 0, asks TEXT NOT NULL DEFAULT '', UNIQUE(channel, external));
CREATE INDEX IF NOT EXISTS messages_channel ON messages(channel, seq);
CREATE TABLE IF NOT EXISTS outbox(seq INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, connection TEXT NOT NULL, channel TEXT NOT NULL, data TEXT NOT NULL);
`

type store struct{ db *sql.DB }

func openStore(path string) (*store, error) {
	if err := durablefs.EnsureDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA busy_timeout=5000; PRAGMA synchronous=FULL;` + schema); err == nil {
		err = os.Chmod(path, 0600)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &store{db: db}, nil
}

func (s *store) tx(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type query interface {
	Exec(string, ...any) (sql.Result, error)
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

func collect[T any](q query, scan func(interface{ Scan(...any) error }) (T, error), text string, args ...any) ([]T, error) {
	rows, err := q.Query(text, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func found(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func scanConnection(row interface{ Scan(...any) error }) (Connection, error) {
	var raw string
	var c Connection
	if err := row.Scan(&raw); err != nil {
		return c, found(err)
	}
	return c, json.Unmarshal([]byte(raw), &c)
}

func (s *store) connections() ([]Connection, error) {
	return collect(s.db, scanConnection, "SELECT data FROM connections ORDER BY rowid")
}

func (s *store) connection(id string) (Connection, error) {
	return scanConnection(s.db.QueryRow("SELECT data FROM connections WHERE id=?", id))
}

func (s *store) saveConnection(c Connection) error {
	// These describe the live connection and are never stored.
	c.Status, c.Error, c.Username, c.Warning = "", "", "", ""
	_, err := s.db.Exec("INSERT INTO connections VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", c.ID, marshal(c))
	return err
}

func (s *store) deleteConnection(id string) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, statement := range []string{
			"DELETE FROM messages WHERE channel IN (SELECT id FROM channels WHERE connection=?)",
			"DELETE FROM outbox WHERE connection=?", "DELETE FROM channels WHERE connection=?",
			"DELETE FROM cursors WHERE connection=?", "DELETE FROM connections WHERE id=?",
		} {
			if _, err := tx.Exec(statement, id); err != nil {
				return err
			}
		}
		return nil
	})
}

const channelColumns = "SELECT data, session, run, reset, greeted, COALESCE((SELECT MAX(at) FROM messages WHERE channel=channels.id),0) FROM channels "

func scanChannel(row interface{ Scan(...any) error }) (Channel, error) {
	var c Channel
	var data, session, current string
	var last int64
	if err := row.Scan(&data, &session, &current, &c.reset, &c.greeted, &last); err != nil {
		return c, found(err)
	}
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		return c, err
	}
	if session != "" {
		c.session = &enginebridge.SessionRef{}
		if err := json.Unmarshal([]byte(session), c.session); err != nil {
			return c, err
		}
	}
	if current != "" {
		c.run = &run{}
		if err := json.Unmarshal([]byte(current), c.run); err != nil {
			return c, err
		}
	}
	if last > 0 {
		c.LastAt = time.UnixMilli(last).UTC()
	}
	return c, nil
}

func channelRow(q query, id string) (Channel, error) {
	return scanChannel(q.QueryRow(channelColumns+"WHERE id=?", id))
}
func (s *store) channel(id string) (Channel, error) { return channelRow(s.db, id) }
func (s *store) channelFor(connection, chat string) (Channel, error) {
	return scanChannel(s.db.QueryRow(channelColumns+"WHERE connection=? AND chat=?", connection, chat))
}
func (s *store) channels(connection string) ([]Channel, error) {
	return collect(s.db, scanChannel, channelColumns+"WHERE connection=? OR ?='' ORDER BY rowid", connection, connection)
}

func saveChannel(q query, c Channel) error {
	session, current := "", ""
	if c.session != nil {
		session = marshal(c.session)
	}
	if c.run != nil {
		current = marshal(c.run)
	}
	c.LastAt = time.Time{}
	_, err := q.Exec(`INSERT INTO channels(id,connection,chat,data,session,run,reset,greeted) VALUES(?,?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET chat=excluded.chat,data=excluded.data,session=excluded.session,run=excluded.run,reset=excluded.reset,greeted=excluded.greeted`,
		c.ID, c.ConnectionID, c.Chat, marshal(c), session, current, c.reset, c.greeted)
	return err
}

// updateChannel changes the current row, so the worker and the settings never
// overwrite each other's fields.
func (s *store) updateChannel(id string, fn func(*sql.Tx, *Channel) error) (Channel, error) {
	var out Channel
	err := s.tx(func(tx *sql.Tx) error {
		c, err := channelRow(tx, id)
		if err != nil {
			return err
		}
		if err := fn(tx, &c); err != nil {
			return err
		}
		out = c
		return saveChannel(tx, c)
	})
	return out, err
}

func (s *store) deleteChannel(id string) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, statement := range []string{"DELETE FROM messages WHERE channel=?", "DELETE FROM outbox WHERE channel=?", "DELETE FROM channels WHERE id=?"} {
			if _, err := tx.Exec(statement, id); err != nil {
				return err
			}
		}
		return nil
	})
}

const messageColumns = "SELECT seq,id,external,thread,reply_thread,sender_id,sender_name,role,text,files,at,addressed FROM messages "

func scanMessage(row interface{ Scan(...any) error }) (Message, error) {
	var m Message
	var files string
	var at int64
	if err := row.Scan(&m.Seq, &m.ID, &m.External, &m.Thread, &m.replyThread, &m.SenderID, &m.SenderName, &m.Role, &m.Text, &files, &at, &m.addressed); err != nil {
		return m, found(err)
	}
	m.At = time.UnixMilli(at).UTC()
	return m, json.Unmarshal([]byte(files), &m.Files)
}

func (s *store) has(channel, external string) (bool, error) {
	var known bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM messages WHERE channel=? AND external=?)", channel, external).Scan(&known)
	return known, err
}

// addMessage reports false when this message was already stored.
func addMessage(q query, channel string, m Message, known bool, question *asks) (bool, error) {
	raw := ""
	if question != nil {
		raw = marshal(question)
	}
	if m.Files == nil {
		m.Files = []enginebridge.ResourceRef{}
	}
	result, err := q.Exec(`INSERT INTO messages(id,channel,external,thread,reply_thread,sender_id,sender_name,role,text,files,at,addressed,known,asks)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(channel,external) DO NOTHING`,
		m.ID, channel, m.External, m.Thread, m.replyThread, m.SenderID, m.SenderName, m.Role, m.Text, marshal(m.Files), m.At.UnixMilli(), m.addressed, known, raw)
	if err != nil {
		return false, err
	}
	added, err := result.RowsAffected()
	if err == nil && added > 0 {
		_, err = q.Exec("DELETE FROM messages WHERE channel=? AND (known=1 OR addressed=0) AND seq <= (SELECT seq FROM messages WHERE channel=? ORDER BY seq DESC LIMIT 1 OFFSET ?)", channel, channel, kept)
	}
	return added > 0, err
}

// recent returns the last messages before a position, oldest first.
func (s *store) recent(channel string, before int64, limit int) ([]Message, error) {
	if before <= 0 {
		before = 1 << 62
	}
	return collect(s.db, scanMessage, "SELECT * FROM ("+messageColumns+"WHERE channel=? AND seq<? ORDER BY seq DESC LIMIT ?) ORDER BY seq", channel, before, limit)
}

func (s *store) search(channel, text string, limit int) ([]Message, error) {
	return collect(s.db, scanMessage, "SELECT * FROM ("+messageColumns+"WHERE channel=? AND instr(lower(text),lower(?))>0 ORDER BY seq DESC LIMIT ?) ORDER BY seq", channel, text, limit)
}

func (s *store) unknown(channel string) ([]Message, error) {
	return collect(s.db, scanMessage, messageColumns+"WHERE channel=? AND known=0 ORDER BY seq", channel)
}

func (s *store) lastExternal(connection string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT c.chat, COALESCE((SELECT external FROM messages WHERE channel=c.id AND role!='self' AND external NOT LIKE 'local:%' ORDER BY seq DESC LIMIT 1),'') FROM channels c WHERE c.connection=?`, connection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var chat, last string
		if err := rows.Scan(&chat, &last); err != nil {
			return nil, err
		}
		out[chat] = last
	}
	return out, rows.Err()
}

// question returns what the message asked, and whether Kami wrote it.
func (s *store) question(channel, external string) (*asks, bool, error) {
	var raw, role string
	err := s.db.QueryRow("SELECT asks, role FROM messages WHERE channel=? AND external=?", channel, external).Scan(&raw, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil || raw == "" {
		return nil, role == roleSelf, err
	}
	var out asks
	return &out, true, json.Unmarshal([]byte(raw), &out)
}

func (s *store) spokeIn(channel, thread string) (bool, error) {
	var n int
	err := s.db.QueryRow("SELECT COUNT(*) FROM messages WHERE channel=? AND thread=? AND role='self'", channel, thread).Scan(&n)
	return n > 0, err
}

func (s *store) cursor(connection, key string) (string, error) {
	var value string
	err := s.db.QueryRow("SELECT value FROM cursors WHERE connection=? AND key=?", connection, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return value, err
}

func (s *store) setCursor(connection, key, value string) error {
	_, err := s.db.Exec("INSERT INTO cursors VALUES(?,?,?) ON CONFLICT(connection,key) DO UPDATE SET value=excluded.value", connection, key, value)
	return err
}

func enqueue(q query, connection, channel string, rows ...outgoing) error {
	for _, row := range rows {
		if _, err := q.Exec("INSERT INTO outbox(id,connection,channel,data) VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING", row.id, connection, channel, marshal(row)); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) outbox(connection string) ([]outgoing, error) {
	return collect(s.db, func(row interface{ Scan(...any) error }) (outgoing, error) {
		var o outgoing
		var raw string
		if err := row.Scan(&o.seq, &o.id, &o.channel, &raw); err != nil {
			return o, err
		}
		return o, json.Unmarshal([]byte(raw), &o)
	}, "SELECT seq,id,channel,data FROM outbox WHERE connection=? ORDER BY seq LIMIT 100", connection)
}
