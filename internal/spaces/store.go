// Package spaces owns account-local applications. It has no Controller or Agent dependency.
package spaces

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go-bot/internal/durablefs"
	_ "modernc.org/sqlite"
)

var ErrConflict = errors.New("space_operation_unavailable")
var ErrDataConflict = errors.New("space_data_changed; read the latest data and merge your changes before saving again")
var ErrInvalid = errors.New("invalid_space_request")
var ErrNotFound = errors.New("space_not_found")

const MaxData = 2 << 20

type Space struct {
	Version     int64  `json:"-"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type"`
	ProjectPath string `json:"projectPath"`
	Published   bool   `json:"published"`
	Pinned      bool   `json:"pinned"`
	UpdatedAt   string `json:"updatedAt"`
}
type Data struct {
	Revision  int64           `json:"revision"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt string          `json:"updatedAt"`
}
type Store struct {
	filesMu      sync.RWMutex // Serializes deletion with publication and upload commits.
	appMu        sync.RWMutex
	appRoot      string
	projectsRoot string
	db           *sql.DB
	assetRoot    string
	mediaCancel  context.CancelFunc
	mediaWake    chan struct{}
	mediaWG      sync.WaitGroup
}

func Open(path, projects string) (*Store, error) {
	if err := durablefs.EnsureDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// A rollback journal supports mounted storage without depending on WAL shared memory.
	_, err = db.Exec(`PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS spaces(id TEXT PRIMARY KEY, title TEXT NOT NULL, type TEXT NOT NULL DEFAULT 'other', version INTEGER NOT NULL DEFAULT 0, pinned INTEGER NOT NULL DEFAULT 1, updated_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS data(space_id TEXT PRIMARY KEY REFERENCES spaces(id), revision INTEGER NOT NULL, value BLOB NOT NULL, updated_at TEXT NOT NULL);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		db.Close()
		return nil, err
	}
	if err := durablefs.SyncDirectory(filepath.Dir(path)); err != nil {
		db.Close()
		return nil, err
	}
	if !filepath.IsAbs(projects) {
		db.Close()
		return nil, ErrInvalid
	}
	if err = durablefs.EnsureDirectory(projects); err != nil {
		db.Close()
		return nil, err
	}
	store := &Store{db: db, assetRoot: filepath.Join(filepath.Dir(path), "assets"), appRoot: filepath.Join(filepath.Dir(path), "apps"), projectsRoot: projects, mediaWake: make(chan struct{}, 1)}
	if err := store.initialize(); err != nil {
		db.Close()
		return nil, err
	}
	store.settleSources()
	store.startMediaWorker()
	return store, nil
}
func (s *Store) Close() error { s.mediaCancel(); s.mediaWG.Wait(); return s.db.Close() }

const timestampLayout = "2006-01-02T15:04:05.000000000Z"

func now() string            { return time.Now().UTC().Format(timestampLayout) }
func validID(id string) bool { return uuid.Validate(id) == nil }
func scan(row interface{ Scan(...any) error }) (Space, error) {
	var v Space
	err := row.Scan(&v.ID, &v.Title, &v.Type, &v.Version, &v.Pinned, &v.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return v, err
}

const columns = "id,title,type,version,pinned,updated_at"

func normalizeType(value string) string {
	switch value {
	case "dashboard", "travel", "shopping", "reading", "work", "finance", "health", "game":
		return value
	default:
		return "other"
	}
}

func (s *Store) Get(ctx context.Context, id string) (Space, error) {
	if !validID(id) {
		return Space{}, ErrNotFound
	}
	v, e := scan(s.db.QueryRowContext(ctx, "SELECT "+columns+" FROM spaces WHERE id=?", id))
	if e == nil {
		s.applicationMetadata(&v)
	}
	return v, e
}
func (s *Store) List(ctx context.Context) ([]Space, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+columns+" FROM spaces ORDER BY pinned DESC,updated_at DESC,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Space{}
	for rows.Next() {
		v, e := scan(rows)
		if e != nil {
			return nil, e
		}
		result = append(result, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i := range result {
		s.applicationMetadata(&result[i])
	}
	return result, nil
}
func (s *Store) Create(ctx context.Context, title, spaceType string) (Space, error) {
	title = strings.TrimSpace(title)
	if title == "" || len(title) > 200 {
		return Space{}, ErrInvalid
	}
	v := Space{ID: uuid.NewString(), Title: title, Type: normalizeType(spaceType), Pinned: true, UpdatedAt: now()}
	return s.create(ctx, v)
}

func (s *Store) create(ctx context.Context, v Space) (Space, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return v, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "INSERT INTO spaces(id,title,type,updated_at) VALUES(?,?,?,?)", v.ID, v.Title, v.Type, v.UpdatedAt)
	if err == nil {
		var empty []byte
		empty, err = compressJSON([]byte(`{}`))
		if err == nil {
			_, err = tx.ExecContext(ctx, "INSERT INTO data VALUES(?,0,?,?)", v.ID, empty, v.UpdatedAt)
		}
	}
	if err != nil {
		return v, err
	}
	if err = durablefs.EnsureDirectory(filepath.Join(s.projectsRoot, v.ID)); err != nil {
		return v, err
	}
	v.ProjectPath = filepath.Join(s.projectsRoot, v.ID)
	return v, tx.Commit()
}
func (s *Store) Update(ctx context.Context, v Space) (Space, error) {
	v.Title = strings.TrimSpace(v.Title)
	v.Type = normalizeType(v.Type)
	if !validID(v.ID) || v.Title == "" || len(v.Title) > 200 {
		return v, ErrInvalid
	}
	res, err := s.db.ExecContext(ctx, "UPDATE spaces SET title=?,type=?,pinned=?,updated_at=?,version=version+1 WHERE id=?", v.Title, v.Type, v.Pinned, now(), v.ID)
	if err != nil {
		return v, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return v, ErrNotFound
	}
	return s.Get(ctx, v.ID)
}
func (s *Store) ReadData(ctx context.Context, id string) (Data, error) {
	var d Data
	var raw []byte
	err := s.db.QueryRowContext(ctx, "SELECT revision,value,updated_at FROM data WHERE space_id=?", id).Scan(&d.Revision, &raw, &d.UpdatedAt)
	if err == nil {
		d.Value, err = decompressJSON(raw, MaxData)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return d, err
}
func (s *Store) WriteData(ctx context.Context, id string, d Data) (Data, error) {
	var obj map[string]json.RawMessage
	if len(d.Value) > MaxData || json.Unmarshal(d.Value, &obj) != nil || obj == nil {
		return Data{}, ErrInvalid
	}
	packed, err := compressJSON(d.Value)
	if err != nil {
		return Data{}, err
	}
	d.UpdatedAt = now()
	err = s.db.QueryRowContext(ctx, "UPDATE data SET revision=revision+1,value=?,updated_at=? WHERE space_id=? RETURNING revision,updated_at", packed, d.UpdatedAt, id).Scan(&d.Revision, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Data{}, ErrNotFound
	}
	return d, err
}

// WriteDataAtRevision is an optimistic lock covering the caller's read/modify/write
// cycle. The conditional update is atomic across HTTP clients and all Agents.
func (s *Store) WriteDataAtRevision(ctx context.Context, id string, d Data) (Data, error) {
	var obj map[string]json.RawMessage
	if d.Revision < 0 || len(d.Value) > MaxData || json.Unmarshal(d.Value, &obj) != nil || obj == nil {
		return Data{}, ErrInvalid
	}
	packed, err := compressJSON(d.Value)
	if err != nil {
		return Data{}, err
	}
	expected := d.Revision
	d.UpdatedAt = now()
	err = s.db.QueryRowContext(ctx, "UPDATE data SET revision=revision+1,value=?,updated_at=? WHERE space_id=? AND revision=? RETURNING revision,updated_at", packed, d.UpdatedAt, id, expected).Scan(&d.Revision, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		if e := s.db.QueryRowContext(ctx, "SELECT 1 FROM data WHERE space_id=?", id).Scan(&exists); errors.Is(e, sql.ErrNoRows) {
			return Data{}, ErrNotFound
		} else if e != nil {
			return Data{}, e
		}
		return Data{}, ErrDataConflict
	}
	return d, err
}
