package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"
	"kami/internal/durablefs"
)

const MaxRecordBytes = 256 << 10
const MaxRecordsBytes = 100 << 20

var ErrRecordTooLarge = errors.New("app_record_too_large")
var ErrRecordStorageFull = errors.New("app_records_storage_full")
var ErrRecordChangeConflict = errors.New("app_record_change_id_reused")

// records is deliberately independent of the catalogue DB and of page storage.
// Tombstones and retry receipts stay with the records across Host restarts.
const recordsSchema = `
PRAGMA synchronous=FULL;
CREATE TABLE IF NOT EXISTS collections(name TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS record_approvals(request TEXT PRIMARY KEY, approval_id TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS records(
 collection TEXT NOT NULL REFERENCES collections(name), id TEXT NOT NULL,
 value TEXT NOT NULL CHECK(json_valid(value) AND json_type(value)='object'),
 deleted INTEGER NOT NULL CHECK(deleted IN (0,1)), position INTEGER NOT NULL,
 updated_at TEXT NOT NULL, PRIMARY KEY(collection,id));
CREATE TABLE IF NOT EXISTS changes(
 position INTEGER PRIMARY KEY AUTOINCREMENT, change_id TEXT NOT NULL UNIQUE,
 request TEXT NOT NULL, collection TEXT NOT NULL, id TEXT NOT NULL,
 operation TEXT NOT NULL, value TEXT NOT NULL, deleted INTEGER NOT NULL,
 updated_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS records_position ON records(collection,position);
`

const recordReadSQL = `SELECT collection,id,value,deleted,position,updated_at FROM records WHERE collection=? AND id=?`
const recordSaveSQL = `INSERT INTO records(collection,id,value,deleted,position,updated_at) VALUES(?,?,?,?,?,?)
ON CONFLICT(collection,id) DO UPDATE SET value=excluded.value,deleted=excluded.deleted,position=excluded.position,updated_at=excluded.updated_at`
const recordLogSQL = `INSERT INTO changes(change_id,request,collection,id,operation,value,deleted,updated_at) VALUES(?,?,?,?,?,?,?,?)`
const recordFieldSQL = `(SELECT value FROM json_each(records.value) WHERE key=?)`
const recordAfterSQL = `SELECT position,change_id,request,collection,id,operation,value,deleted,updated_at FROM changes WHERE position>? ORDER BY position LIMIT ?`

// Record.Value contains user fields; IDs, tombstones and sync metadata are kept
// outside it. A deletion has {} as its value and remains in RecordChanges.
type Record struct {
	Collection string          `json:"collection"`
	ID         string          `json:"id"`
	Value      json.RawMessage `json:"value"`
	Deleted    bool            `json:"deleted"`
	Position   int64           `json:"position"`
	UpdatedAt  string          `json:"updatedAt"`
}

// RecordMutation needs a stable ChangeID chosen before queuing offline. put
// creates a missing record (and may omit ID); patch needs an existing record.
// Both merge supplied top-level fields, including null values, by arrival order.
// A deleted ID cannot be reused: a new record must get a new ID.
type RecordMutation struct {
	ChangeID   string          `json:"changeId"`
	Operation  string          `json:"operation"`
	Collection string          `json:"collection"`
	ID         string          `json:"id,omitempty"`
	Value      json.RawMessage `json:"value,omitempty"`
}

type RecordResult struct {
	ChangeID  string `json:"changeId"`
	Operation string `json:"operation"`
	Record    Record `json:"record"`
	Position  int64  `json:"position"`
	Replayed  bool   `json:"replayed,omitempty"`
}

type RecordChangePage struct {
	Changes []RecordResult `json:"changes"`
	// Position is the last returned position, or after for an empty page. Clients
	// must use this cursor, rather than skipping to the current Host position.
	Position int64 `json:"position"`
	More     bool  `json:"more"`
}

type RecordListOptions struct {
	// A literal top-level field maps to an equality value or
	// {eq,ne,gt,gte,lt,lte: value}. Dots and quotes are part of the field name.
	Where   map[string]any `json:"where,omitempty"`
	OrderBy string         `json:"orderBy,omitempty"` // -field means descending.
	Limit   int            `json:"limit,omitempty"`
	Offset  int            `json:"offset,omitempty"`
}

func (s *Store) recordsPath(id string) string { return filepath.Join(s.appRoot, id, "records.sqlite") }

// Callers hold filesMu until the returned database is closed, so deleting an
// App cannot remove its files and then have an in-flight save recreate them.
func (s *Store) openRecords(ctx context.Context, id string) (*sql.DB, error) {
	if !validID(id) {
		return nil, ErrNotFound
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, "SELECT 1 FROM apps WHERE id=?", id).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	path := s.recordsPath(id)
	if err := durablefs.EnsureDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Set("_txlock", "immediate")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	fail := func(err error) (*sql.DB, error) { db.Close(); return nil, recordStorageError(err) }
	if _, err := db.ExecContext(ctx, recordsSchema); err != nil {
		return fail(err)
	}
	var pageSize int64
	if err := db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
		return fail(err)
	}
	// SQLite enforces the whole database budget, including the offline change
	// history and retry receipts, inside the same transaction as each write.
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA max_page_count=%d", MaxRecordsBytes/pageSize)); err != nil {
		return fail(err)
	}
	if err := durablefs.SyncDirectory(filepath.Dir(path)); err != nil {
		return fail(err)
	}
	return db, nil
}

func recordStorageError(err error) error {
	var sqliteError interface{ Code() int }
	if errors.As(err, &sqliteError) && sqliteError.Code()&255 == 13 {
		return errors.Join(ErrRecordStorageFull, err)
	}
	return err
}

func validRecordName(name string) bool { return name != "" && !strings.ContainsRune(name, 0) }

func scanRecord(row interface{ Scan(...any) error }) (Record, error) {
	var r Record
	var raw string
	err := row.Scan(&r.Collection, &r.ID, &raw, &r.Deleted, &r.Position, &r.UpdatedAt)
	r.Value = json.RawMessage(raw)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return r, err
}

// RecordBatchNeedsApproval reports the APP3 destructive-operation boundary.
// The Host must obtain the owner's approval before passing such a batch to
// WriteRecords. Page edits and authorized Host writes use the same storage API.
func RecordBatchNeedsApproval(batch []RecordMutation) bool { return recordDeleteCount(batch) > 20 }

func recordDeleteCount(batch []RecordMutation) int {
	seen := map[[2]string]bool{}
	for _, m := range batch {
		if m.Operation == "delete" {
			seen[[2]string{m.Collection, m.ID}] = true
		}
	}
	return len(seen)
}

// WriteRecords commits a batch and its retry receipts atomically. An error is
// returned with its batch index and change ID; no earlier mutation in the batch
// is saved. Duplicate IDs with different contents are reported, not discarded.
func (s *Store) WriteRecords(ctx context.Context, id string, batch []RecordMutation) ([]RecordResult, error) {
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	db, err := s.openRecords(ctx, id)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	result := make([]RecordResult, 0, len(batch))
	var newest int64
	for i, m := range batch {
		r, err := applyRecord(ctx, tx, m)
		if err != nil {
			return nil, fmt.Errorf("record change %d (%s): %w", i, m.ChangeID, recordStorageError(err))
		}
		result = append(result, r)
		if !r.Replayed {
			newest = r.Position
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, recordStorageError(err)
	}
	if newest != 0 {
		s.announce(id, newest)
	}
	return result, nil
}

func applyRecord(ctx context.Context, tx *sql.Tx, m RecordMutation) (RecordResult, error) {
	if !validRecordName(m.ChangeID) || !validRecordName(m.Collection) || strings.ContainsRune(m.ID, 0) {
		return RecordResult{}, ErrInvalid
	}
	var fields map[string]json.RawMessage
	switch m.Operation {
	case "put", "patch":
		if len(m.Value) > MaxRecordBytes {
			return RecordResult{}, ErrRecordTooLarge
		}
		if json.Unmarshal(m.Value, &fields) != nil || fields == nil {
			return RecordResult{}, ErrInvalid
		}
		m.Value, _ = json.Marshal(fields)
		if m.Operation == "patch" && m.ID == "" {
			return RecordResult{}, ErrInvalid
		}
	case "delete":
		if m.ID == "" {
			return RecordResult{}, ErrInvalid
		}
		m.Value = nil
	default:
		return RecordResult{}, ErrInvalid
	}
	request, err := json.Marshal(m)
	if err != nil {
		return RecordResult{}, err
	}
	replay, oldRequest, err := scanRecordChange(tx.QueryRowContext(ctx, "SELECT position,change_id,request,collection,id,operation,value,deleted,updated_at FROM changes WHERE change_id=?", m.ChangeID))
	if err == nil {
		if oldRequest != string(request) {
			return RecordResult{}, ErrRecordChangeConflict
		}
		replay.Replayed = true
		return replay, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return RecordResult{}, err
	}
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	r, err := scanRecord(tx.QueryRowContext(ctx, recordReadSQL, m.Collection, m.ID))
	if errors.Is(err, ErrNotFound) {
		if m.Operation == "patch" {
			return RecordResult{}, ErrNotFound
		}
		r = Record{Collection: m.Collection, ID: m.ID, Value: json.RawMessage(`{}`)}
	} else if err != nil {
		return RecordResult{}, err
	}
	if m.Operation == "delete" {
		r.Deleted = true
		r.Value = json.RawMessage(`{}`)
	}
	if !r.Deleted {
		var value map[string]json.RawMessage
		if err := json.Unmarshal(r.Value, &value); err != nil {
			return RecordResult{}, err
		}
		for key, v := range fields {
			value[key] = v
		}
		r.Value, err = json.Marshal(value)
		if err != nil {
			return RecordResult{}, err
		}
		if len(r.Value) > MaxRecordBytes {
			return RecordResult{}, ErrRecordTooLarge
		}
	}
	r.UpdatedAt = now()
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO collections(name) VALUES(?)", m.Collection); err != nil {
		return RecordResult{}, err
	}
	saved, err := tx.ExecContext(ctx, recordLogSQL, m.ChangeID, string(request), m.Collection, m.ID, m.Operation, string(r.Value), r.Deleted, r.UpdatedAt)
	if err != nil {
		return RecordResult{}, err
	}
	r.Position, err = saved.LastInsertId()
	if err != nil {
		return RecordResult{}, err
	}
	if _, err := tx.ExecContext(ctx, recordSaveSQL, m.Collection, m.ID, string(r.Value), r.Deleted, r.Position, r.UpdatedAt); err != nil {
		return RecordResult{}, err
	}
	return RecordResult{ChangeID: m.ChangeID, Operation: m.Operation, Record: r, Position: r.Position}, nil
}

func scanRecordChange(row interface{ Scan(...any) error }) (RecordResult, string, error) {
	var r RecordResult
	var request, value string
	err := row.Scan(&r.Position, &r.ChangeID, &request, &r.Record.Collection, &r.Record.ID, &r.Operation, &value, &r.Record.Deleted, &r.Record.UpdatedAt)
	r.Record.Value = json.RawMessage(value)
	r.Record.Position = r.Position
	return r, request, err
}

func (s *Store) GetRecord(ctx context.Context, id, collection, key string) (Record, error) {
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	db, err := s.openRecords(ctx, id)
	if err != nil {
		return Record{}, err
	}
	defer db.Close()
	r, err := scanRecord(db.QueryRowContext(ctx, recordReadSQL, collection, key))
	if err == nil && r.Deleted {
		return Record{}, ErrNotFound
	}
	return r, err
}

func (s *Store) RecordCollections(ctx context.Context, id string) ([]string, error) {
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	db, err := s.openRecords(ctx, id)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT name FROM collections ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		result = append(result, name)
	}
	return result, rows.Err()
}

// RecordChanges is the durable watch feed. A stream listener wakes clients;
// clients replay this feed after their saved cursor, including after reconnects.
func (s *Store) RecordChanges(ctx context.Context, id string, after int64, limit int) (RecordChangePage, error) {
	page := RecordChangePage{Changes: []RecordResult{}, Position: after}
	if after < 0 || limit < 0 || limit > 1000 {
		return page, ErrInvalid
	}
	if limit == 0 {
		limit = 1000
	}
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	db, err := s.openRecords(ctx, id)
	if err != nil {
		return page, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, recordAfterSQL, after, limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		r, _, err := scanRecordChange(rows)
		if err != nil {
			return page, err
		}
		if len(page.Changes) == limit {
			page.More = true
			break
		}
		page.Changes = append(page.Changes, r)
		page.Position = r.Position
	}
	return page, rows.Err()
}

func (s *Store) ListRecords(ctx context.Context, id, collection string, opts RecordListOptions) ([]Record, error) {
	if !validRecordName(collection) || opts.Limit < 0 || opts.Limit > 1000 || opts.Offset < 0 {
		return nil, ErrInvalid
	}
	if opts.Limit == 0 {
		opts.Limit = 1000
	}
	query := "SELECT collection,id,value,deleted,position,updated_at FROM records WHERE collection=? AND deleted=0"
	args := []any{collection}
	keys := make([]string, 0, len(opts.Where))
	for k := range opts.Where {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		comparisons, ok := opts.Where[key].(map[string]any)
		if !ok {
			comparisons = map[string]any{"eq": opts.Where[key]}
		}
		operators := map[string]string{"eq": "IS", "ne": "IS NOT", "gt": ">", "gte": ">=", "lt": "<", "lte": "<="}
		names := make([]string, 0, len(comparisons))
		for name := range comparisons {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			operator, ok := operators[name]
			if !ok {
				return nil, ErrInvalid
			}
			value := comparisons[name]
			if b, ok := value.(bool); ok {
				if b {
					value = 1
				} else {
					value = 0
				}
			}
			query += " AND " + recordFieldSQL + " " + operator + " ?"
			args = append(args, key, value)
		}
	}
	if opts.OrderBy != "" {
		desc := strings.HasPrefix(opts.OrderBy, "-")
		query += " ORDER BY " + recordFieldSQL
		args = append(args, strings.TrimPrefix(opts.OrderBy, "-"))
		if desc {
			query += " DESC"
		}
		query += ",id"
	} else {
		query += " ORDER BY id"
	}
	query += " LIMIT ? OFFSET ?"
	args = append(args, opts.Limit, opts.Offset)
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	db, err := s.openRecords(ctx, id)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Record{}
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

// RecordPosition is the current per-app Host sequence, including tombstones.
func (s *Store) RecordPosition(ctx context.Context, id string) (int64, error) {
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	return s.recordPosition(ctx, id)
}

// recordPosition also serves callers already holding filesMu exclusively.
func (s *Store) recordPosition(ctx context.Context, id string) (int64, error) {
	db, err := s.openRecords(ctx, id)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var position int64
	err = db.QueryRowContext(ctx, "SELECT COALESCE(MAX(position),0) FROM changes").Scan(&position)
	return position, err
}
