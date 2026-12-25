// Package apps owns account-local applications. It has no Controller or Agent dependency.
package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/internal/durablefs"
	_ "modernc.org/sqlite"
)

var ErrConflict = errors.New("app_operation_unavailable")
var ErrDataConflict = errors.New("app_data_changed; read the latest data and merge your changes before saving again")
var ErrInvalid = errors.New("invalid_app_request")
var ErrNotFound = errors.New("app_not_found")

const MaxData = 2 << 20

type App struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type"`
	ProjectPath string `json:"projectPath"`
	Published   bool   `json:"published"`
	Pinned      bool   `json:"pinned"`
	UpdatedAt   string `json:"updatedAt"`
	// Build is the live build, or empty for a draft. Position is the revision of
	// the data. Clients send both back with an update, which ignores them.
	Build    string `json:"build,omitempty"`
	Position int64  `json:"position"`
}
type Data struct {
	Revision  int64           `json:"revision"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt string          `json:"updatedAt"`
}
type Store struct {
	// Taken in this order, and before a database transaction.
	filesMu   sync.RWMutex // Serializes deletion with publication and upload commits.
	publishMu sync.Mutex   // Serializes storing and sweeping build files.
	changeMu  sync.Mutex   // Held from saving a change until it is announced.
	appMu     sync.RWMutex // Protects each App's builds.json and the files it needs.

	tell         func(Change)
	listsMu      sync.Mutex
	lists        map[string]map[string]Build // By App and build. A build's list never changes.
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
 CREATE TABLE IF NOT EXISTS apps(id TEXT PRIMARY KEY, title TEXT NOT NULL, type TEXT NOT NULL DEFAULT 'other', pinned INTEGER NOT NULL DEFAULT 1, updated_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS data(app_id TEXT PRIMARY KEY REFERENCES apps(id), revision INTEGER NOT NULL, value BLOB NOT NULL, updated_at TEXT NOT NULL);`)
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
	store := &Store{db: db, lists: map[string]map[string]Build{}, assetRoot: filepath.Join(filepath.Dir(path), "assets"), appRoot: filepath.Join(filepath.Dir(path), "apps"), projectsRoot: projects, mediaWake: make(chan struct{}, 1)}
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

func now() string            { return clock.Now().UTC().Format(timestampLayout) }
func validID(id string) bool { return uuid.Validate(id) == nil }
func scan(row interface{ Scan(...any) error }) (App, error) {
	var v App
	err := row.Scan(&v.ID, &v.Title, &v.Type, &v.Pinned, &v.UpdatedAt, &v.Position)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return v, err
}

const selectApps = "SELECT a.id,a.title,a.type,a.pinned,a.updated_at,d.revision FROM apps a JOIN data d ON d.app_id=a.id "

func normalizeType(value string) string {
	switch value {
	case "dashboard", "travel", "shopping", "reading", "work", "finance", "health", "game":
		return value
	default:
		return "other"
	}
}

func (s *Store) Get(ctx context.Context, id string) (App, error) {
	if !validID(id) {
		return App{}, ErrNotFound
	}
	v, e := scan(s.db.QueryRowContext(ctx, selectApps+"WHERE a.id=?", id))
	if e == nil {
		e = s.applicationMetadata(&v)
	}
	return v, e
}
func (s *Store) List(ctx context.Context) ([]App, error) {
	rows, err := s.db.QueryContext(ctx, selectApps+"ORDER BY a.pinned DESC,a.updated_at DESC,a.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []App{}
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
		if err := s.applicationMetadata(&result[i]); err != nil {
			slog.Error("read an App's builds", "app", result[i].ID, "error", err) // The other Apps still work.
		}
	}
	return result, nil
}
func (s *Store) Create(ctx context.Context, title, appType string) (App, error) {
	title = strings.TrimSpace(title)
	if title == "" || len(title) > 200 {
		return App{}, ErrInvalid
	}
	v := App{ID: uuid.NewString(), Title: title, Type: normalizeType(appType), Pinned: true, UpdatedAt: now()}
	return s.create(ctx, v)
}

func (s *Store) create(ctx context.Context, v App) (App, error) {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	if err := s.applicationMetadata(&v); err != nil {
		return v, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return v, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "INSERT INTO apps(id,title,type,updated_at) VALUES(?,?,?,?)", v.ID, v.Title, v.Type, v.UpdatedAt)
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
	if err = tx.Commit(); err != nil {
		return v, err
	}
	s.announce(v.ID, 0)
	return v, nil
}
func (s *Store) Update(ctx context.Context, v App) (App, error) {
	v.Title = strings.TrimSpace(v.Title)
	v.Type = normalizeType(v.Type)
	if !validID(v.ID) || v.Title == "" || len(v.Title) > 200 {
		return v, ErrInvalid
	}
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	res, err := s.db.ExecContext(ctx, "UPDATE apps SET title=?,type=?,pinned=?,updated_at=? WHERE id=?", v.Title, v.Type, v.Pinned, now(), v.ID)
	if err != nil {
		return v, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return v, ErrNotFound
	}
	v, err = s.Get(ctx, v.ID)
	if err != nil {
		s.emit(Change{}) // It is saved, but where the App stands is unknown.
		return v, err
	}
	s.announce(v.ID, v.Position)
	return v, nil
}
func (s *Store) ReadData(ctx context.Context, id string) (Data, error) {
	var d Data
	var raw []byte
	err := s.db.QueryRowContext(ctx, "SELECT revision,value,updated_at FROM data WHERE app_id=?", id).Scan(&d.Revision, &raw, &d.UpdatedAt)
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
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	d.UpdatedAt = now()
	err = s.db.QueryRowContext(ctx, "UPDATE data SET revision=revision+1,value=?,updated_at=? WHERE app_id=? RETURNING revision,updated_at", packed, d.UpdatedAt, id).Scan(&d.Revision, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Data{}, ErrNotFound
	}
	if err == nil {
		s.announce(id, d.Revision)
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
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	expected := d.Revision
	d.UpdatedAt = now()
	err = s.db.QueryRowContext(ctx, "UPDATE data SET revision=revision+1,value=?,updated_at=? WHERE app_id=? AND revision=? RETURNING revision,updated_at", packed, d.UpdatedAt, id, expected).Scan(&d.Revision, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		if e := s.db.QueryRowContext(ctx, "SELECT 1 FROM data WHERE app_id=?", id).Scan(&exists); errors.Is(e, sql.ErrNoRows) {
			return Data{}, ErrNotFound
		} else if e != nil {
			return Data{}, e
		}
		return Data{}, ErrDataConflict
	}
	if err == nil {
		s.announce(id, d.Revision)
	}
	return d, err
}
