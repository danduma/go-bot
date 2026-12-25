package apps

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// Import installs source and a prebuilt app as an ordinary, independent App.
// The transport folders never become part of the source project. No package
// code is executed and no private business data or uploads are imported.
func (s *Store) Import(ctx context.Context, title, kind, project, app string, record func(App) error) (result App, err error) {
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	title = strings.TrimSpace(title)
	if title == "" || len(title) > 200 {
		return result, ErrInvalid
	}
	v := App{ID: uuid.NewString(), Title: title, Type: normalizeType(kind), Pinned: true, UpdatedAt: now()}
	created := false
	defer func() {
		if err == nil {
			return
		}
		if created {
			s.changeMu.Lock()
			tx, e := s.db.BeginTx(context.WithoutCancel(ctx), nil)
			if e == nil {
				_, e = tx.Exec("DELETE FROM data WHERE app_id=?", v.ID)
				if e == nil {
					_, e = tx.Exec("DELETE FROM apps WHERE id=?", v.ID)
				}
				if e == nil {
					e = tx.Commit()
				} else {
					_ = tx.Rollback()
				}
			}
			if e == nil {
				s.emit(Change{App: v.ID, Deleted: true})
			}
			s.changeMu.Unlock()
			err = errors.Join(err, e)
		}
		err = errors.Join(err, os.RemoveAll(filepath.Join(s.projectsRoot, v.ID)), os.RemoveAll(filepath.Join(s.appRoot, v.ID)))
	}()
	source, err := os.OpenRoot(project)
	if err != nil {
		return result, err
	}
	defer source.Close()
	if err = copyApplication(ctx, source, filepath.Join(s.projectsRoot, v.ID)); err != nil {
		return result, err
	}
	// The build comes before the App itself, so nobody sees it as a draft.
	build, origin, err := s.stage(ctx, v.ID, filepath.Dir(app), filepath.Base(app))
	if err != nil {
		return result, err
	}
	if _, err = s.goLive(ctx, v.ID, build, origin, Data{Value: json.RawMessage(`{}`), UpdatedAt: v.UpdatedAt}); err != nil {
		return result, err
	}
	result, err = s.create(ctx, v)
	if err != nil {
		return result, err
	}
	created = true
	if record != nil {
		err = record(result)
	}
	return result, err
}
