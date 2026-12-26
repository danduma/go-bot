// Package apps owns account-local applications. It has no Controller or Agent dependency.
package apps

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/internal/approvals"
	"kami/internal/credentials"
	"kami/internal/durablefs"
	_ "modernc.org/sqlite"
)

var ErrConflict = errors.New("app_operation_unavailable")
var ErrInvalid = errors.New("invalid_app_request")
var ErrNotFound = errors.New("app_not_found")

type App struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type"`
	ProjectPath string `json:"projectPath"`
	Published   bool   `json:"published"`
	Pinned      bool   `json:"pinned"`
	UpdatedAt   string `json:"updatedAt"`
	// Build is the live build; Position is the record change sequence.
	// Metadata updates ignore these server-owned values.
	Build    string `json:"build,omitempty"`
	Position int64  `json:"position"`
	// Undo is the build that Undo would bring back. It is left out if there is none.
	Undo string `json:"undo,omitempty"`
	// Topic is the slug of the topic the App belongs to, and Tile its live line in Kami.
	// They have their own operations, so an old copy of the App cannot bring them back.
	Topic string `json:"topic,omitempty"`
	Tile  string `json:"tile,omitempty"`
	// Chat is the App's own chat. It follows from the ID; see ChatOf.
	Chat string `json:"chat"`
	// Market tells an App that came from the market from the owner's own. See Grants.
	Market bool `json:"market,omitempty"`
	// Presentation is filled in for the list of Apps.
	Presentation *Presentation `json:"presentation,omitempty"`
}
type recordSnapshot struct {
	Revision  int64
	Value     []byte
	UpdatedAt string
}
type Store struct {
	// CheckTopic says why an App cannot be put in a topic. Set it before the first change.
	CheckTopic func(slug string) error
	// ChatTopic is the topic of a chat, for the Apps made there.
	ChatTopic func(chat string) string
	// MakeChat makes the chat of an App, or gives it the App's new title. It can be repeated.
	// DropChat removes the chat of a deleted App; one that is gone already is no error.
	MakeChat func(context.Context, App) error
	DropChat func(ctx context.Context, id string) error
	// DropInstall forgets that a deleted App came from the market.
	DropInstall func(ctx context.Context, id string) error
	// LegacyMarket also knows Apps that were installed before the Store kept their origin.
	// It runs while the Store reads its database, so it must not call the Store.
	LegacyMarket func(id string) bool
	// OnGrantsChanged hears that the owner changed what an App may do.
	OnGrantsChanged func()
	// Undone hears that a build of an App was undone, and who asked for that. The project has
	// its earlier files by then.
	Undone func(ctx context.Context, app App, build string, by approvals.Origin)
	// Look opens a build in a browser before it is published, and returns what
	// check_runtime.mjs printed. Without it nothing is checked. Set it before the first
	// publication.
	Look func(context.Context, LookProcess) ([]byte, error)

	keys       *credentials.Store
	desk       *approvals.Service
	deskOrigin func() approvals.Origin
	askMu      sync.Mutex // Held while a request for the owner is made, so that it is made once.
	// Taken in this order, and before a database transaction.
	publishMu sync.Mutex   // Serializes storing and sweeping build files.
	filesMu   sync.RWMutex // Serializes deletion with publication and upload commits.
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
 CREATE TABLE IF NOT EXISTS apps(id TEXT PRIMARY KEY, title TEXT NOT NULL, type TEXT NOT NULL DEFAULT 'other', pinned INTEGER NOT NULL DEFAULT 1, updated_at TEXT NOT NULL);`)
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
func (s *Store) scan(row interface{ Scan(...any) error }) (App, error) {
	var v App
	err := row.Scan(&v.ID, &v.Title, &v.Type, &v.Pinned, &v.UpdatedAt, &v.Position, &v.Topic, &v.Tile, &v.Market)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	v.Market = v.Market || err == nil && s.LegacyMarket != nil && s.LegacyMarket(v.ID)
	return v, err
}

const selectApps = "SELECT a.id,a.title,a.type,a.pinned,a.updated_at,0,COALESCE(p.topic,''),COALESCE(p.tile,''),m.app_id IS NOT NULL FROM apps a LEFT JOIN app_places p ON p.app_id=a.id LEFT JOIN market_apps m ON m.app_id=a.id "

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
	v, e := s.scan(s.db.QueryRowContext(ctx, selectApps+"WHERE a.id=?", id))
	if e == nil {
		e = s.applicationMetadata(&v)
		if e == nil {
			e = s.describeRecordPosition(ctx, &v)
		}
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
		v, e := s.scan(rows)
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
		if err := s.describeRecordPosition(ctx, &result[i]); err != nil {
			slog.Error("read an App's record position", "app", result[i].ID, "error", err)
		}
		if err := s.applicationMetadata(&result[i]); err != nil {
			slog.Error("read an App's builds", "app", result[i].ID, "error", err) // The other Apps still work.
		} else if result[i].Presentation, err = s.look(result[i].ID); err != nil {
			slog.Error("read how an App looks", "app", result[i].ID, "error", err)
		}
	}
	return result, nil
}
func (s *Store) Create(ctx context.Context, title, appType string) (App, error) {
	return s.CreateIn(ctx, title, appType, "")
}

// CreateIn makes an App that belongs to a topic.
func (s *Store) CreateIn(ctx context.Context, title, appType, topic string) (App, error) {
	title = strings.TrimSpace(title)
	if title == "" || len(title) > 200 {
		return App{}, ErrInvalid
	}
	if err := s.checkTopic(topic); err != nil {
		return App{}, err
	}
	v := App{ID: uuid.NewString(), Title: title, Type: normalizeType(appType), Pinned: true, UpdatedAt: now(), Topic: topic}
	v, err := s.create(ctx, v, false)
	if err == nil {
		s.makeChat(ctx, v)
	}
	return v, err
}

func (s *Store) create(ctx context.Context, v App, market bool) (App, error) {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	v.Market = market
	if err := s.applicationMetadata(&v); err != nil {
		return v, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return v, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "INSERT INTO apps(id,title,type,updated_at) VALUES(?,?,?,?)", v.ID, v.Title, v.Type, v.UpdatedAt)
	if err == nil && v.Topic != "" {
		_, err = tx.ExecContext(ctx, "INSERT INTO app_places(app_id,topic) VALUES(?,?)", v.ID, v.Topic)
	}
	if err == nil && market {
		_, err = tx.ExecContext(ctx, "INSERT INTO market_apps(app_id) VALUES(?)", v.ID)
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
	before, err := s.Get(ctx, v.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return v, err
	}
	v, err = s.update(ctx, v)
	if err == nil && v.Title != before.Title {
		s.makeChat(ctx, v)
	}
	return v, err
}

func (s *Store) update(ctx context.Context, v App) (App, error) {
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
