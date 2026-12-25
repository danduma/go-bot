package apps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// Delete is idempotent: retrying also removes any files left by an interrupted
// deletion. Only paths derived from a validated local UUID are removed.
func (s *Store) Delete(ctx context.Context, id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	s.appMu.Lock()
	defer s.appMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"assets", "data"} {
		if _, err = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE app_id=?", id); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, "DELETE FROM apps WHERE id=?", id)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 0 {
		s.emit(Change{App: id, Deleted: true})
	}
	s.listsMu.Lock()
	delete(s.lists, id)
	s.listsMu.Unlock()
	// Media processing only writes inside existing asset directories; it cannot
	// recreate these paths after they are removed. In-flight uploads recheck the DB.
	return errors.Join(os.RemoveAll(filepath.Join(s.appRoot, id)), os.RemoveAll(filepath.Join(s.projectsRoot, id)), os.RemoveAll(filepath.Join(s.assetRoot, id)))
}
