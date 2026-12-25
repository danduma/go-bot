package approvals

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"kami/harness/clock"
	"kami/internal/cards"

	_ "modernc.org/sqlite"
)

// started is set just before a change is made. After a restart it separates what
// was only allowed from what may already have happened. ask_first lists the requests
// with Origin.AskFirst, and origin_duties holds Origin.Duties as JSON; as their own tables
// they also fit files saved without them.
const schema = `
CREATE TABLE IF NOT EXISTS requests (
	id TEXT PRIMARY KEY, kind TEXT NOT NULL,
	chat TEXT NOT NULL, task TEXT NOT NULL, job TEXT NOT NULL, duty TEXT NOT NULL, connection TEXT NOT NULL,
	title TEXT NOT NULL, reason TEXT NOT NULL, detail TEXT NOT NULL, payload BLOB, hash TEXT NOT NULL,
	state TEXT NOT NULL, answered_by TEXT NOT NULL DEFAULT '', outcome TEXT NOT NULL DEFAULT '',
	created INTEGER NOT NULL, shown INTEGER NOT NULL, answered INTEGER NOT NULL DEFAULT 0,
	started INTEGER NOT NULL DEFAULT 0, finished INTEGER NOT NULL DEFAULT 0, reported INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS requests_state ON requests(state);
CREATE TABLE IF NOT EXISTS ask_first (request TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS origin_duties (request TEXT PRIMARY KEY, duties TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS settings (name TEXT PRIMARY KEY, value INTEGER NOT NULL);
`

func openDatabase(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Requests hold mail and other private text. SQLite gives its extra files the
	// mode of this one.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	// FULL: that a change has begun must be on disk before it is made.
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err == nil {
		_, err = db.Exec("UPDATE requests SET state=?,outcome=?,finished=?,payload=NULL WHERE state=? AND started>0",
			Unclear, "Kami stopped while making this change and cannot tell whether it was made.", clock.Now().UnixMilli(), Allowed)
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func (c Card) clean() Card {
	text := func(value string) string { return strings.ToValidUTF8(value, "\uFFFD") }
	c.Title, c.Reason, c.Detail = strings.TrimSpace(text(c.Title)), strings.TrimSpace(text(c.Reason)), text(c.Detail)
	return c
}

// fingerprint covers what the card shows and what will be done.
func (d Draft) fingerprint() string {
	data, _ := json.Marshal(struct {
		Draft
		Payload []byte `json:"payload"`
	}{d, d.Payload})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// editedHash names the version that the owner made by sending text from the card
// with this hash. The same answer sent again gives the same hash.
func editedHash(hash string, text cards.DraftText) string {
	data, _ := json.Marshal(struct {
		Hash string
		Text cards.DraftText
	}{hash, text})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *Service) insert(r Request) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO requests(id,kind,chat,task,job,duty,connection,title,reason,detail,payload,hash,state,created,shown)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.Kind, r.Chat, r.Task, r.Job, r.Duty, r.Connection, r.Title, r.Reason, r.Detail, r.Payload, r.Hash, r.State, r.CreatedAt, r.ShownAt); err != nil {
		return err
	}
	if r.AskFirst {
		if _, err := tx.Exec("INSERT INTO ask_first(request) VALUES(?)", r.ID); err != nil {
			return err
		}
	}
	if len(r.Duties) > 0 {
		duties, err := json.Marshal(r.Duties)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO origin_duties(request,duties) VALUES(?,?)", r.ID, string(duties)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// update reports whether a request was changed.
func (s *Service) update(query string, args ...any) (bool, error) {
	result, err := s.db.Exec(query, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *Service) list(where string, args ...any) ([]Request, error) {
	return s.read("NULL", where, args...)
}

// read is list with a value for Payload: the column, or NULL to leave it out.
func (s *Service) read(payload, where string, args ...any) ([]Request, error) {
	rows, err := s.db.Query(`SELECT id,kind,chat,task,job,duty,connection,id IN (SELECT request FROM ask_first),(SELECT duties FROM origin_duties WHERE request=requests.id),title,reason,detail,`+payload+`,hash,state,answered_by,outcome,created,shown,answered,finished
		FROM requests WHERE `+where+" ORDER BY created, rowid", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Request{}
	for rows.Next() {
		var r Request
		var duties []byte
		if err := rows.Scan(&r.ID, &r.Kind, &r.Chat, &r.Task, &r.Job, &r.Duty, &r.Connection, &r.AskFirst, &duties, &r.Title, &r.Reason, &r.Detail, &r.Payload, &r.Hash,
			&r.State, &r.AnsweredBy, &r.Outcome, &r.CreatedAt, &r.ShownAt, &r.AnsweredAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		if duties != nil {
			if err := json.Unmarshal(duties, &r.Duties); err != nil {
				return nil, err
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Get returns one request in any state, without its payload.
func (s *Service) Get(id string) (Request, error) {
	list, err := s.list("id=?", id)
	if err != nil {
		return Request{}, err
	}
	if len(list) == 0 {
		return Request{}, ErrNotFound
	}
	return list[0], nil
}

// Waiting lists what the owner has to decide, from every chat, oldest first.
func (s *Service) Waiting() ([]Request, error) { return s.list("state=?", Waiting) }

// WaitingIn lists what waits in one chat, with the payloads. They are for the Host,
// which makes drafts from them.
func (s *Service) WaitingIn(chat string) ([]Request, error) {
	return s.read("payload", "state=? AND chat=?", Waiting, chat)
}

func (s *Service) payload(id string) ([]byte, error) {
	var data []byte
	err := s.db.QueryRow("SELECT payload FROM requests WHERE id=?", id).Scan(&data)
	return data, err
}

// TypedYes tells whether a typed "yes" is enough. It is off until the owner
// switches it on.
func (s *Service) TypedYes() (bool, error) {
	var on bool
	err := s.db.QueryRow("SELECT value FROM settings WHERE name='typed_yes'").Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return on, err
}

func (s *Service) SetTypedYes(on bool) error {
	_, err := s.db.Exec("INSERT INTO settings(name,value) VALUES('typed_yes',?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", on)
	return err
}
