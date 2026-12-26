package apps

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"kami/internal/durablefs"
)

// PreviousSource is where Replace keeps the source that it replaced.
func (s *Store) PreviousSource(id string) string {
	return filepath.Join(s.appRoot, id, "previous-source")
}

// replacedSource holds the old source until a replacement is recorded.
func (s *Store) replacedSource(id string) string {
	return filepath.Join(s.appRoot, id, "replaced-source")
}

// Replace gives an existing App another source and build, then calls record.
// Its title, JSON and uploads stay. After any failure the old source and build are
// back in place, so a repeated Replace still keeps it as the previous source.
func (s *Store) Replace(ctx context.Context, id, project, app string, record func(App) error) (App, error) {
	v, err := s.Get(ctx, id)
	if err != nil {
		return v, err
	}
	// Before the locks, which would keep every App from its records meanwhile.
	if err := s.checkFolder(ctx, v, app); err != nil {
		return v, err
	}
	// First, because a build that is being checked is not published yet, and the sweep
	// would remove its files.
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	if v, err = s.Get(ctx, id); err != nil {
		return v, err
	}
	if err := errors.Join(s.settleSource(id), s.settleUndo(id)); err != nil {
		return v, err
	}
	source, err := os.OpenRoot(project)
	if err != nil {
		return v, err
	}
	defer source.Close()
	parent := filepath.Join(s.appRoot, id)
	if err := durablefs.EnsureDirectory(parent); err != nil {
		return v, err
	}
	staging, err := os.MkdirTemp(parent, "source-")
	if err != nil {
		return v, err
	}
	defer os.RemoveAll(staging)
	next := filepath.Join(staging, "next")
	if err := copyApplication(ctx, source, next); err != nil {
		return v, err
	}
	before, err := s.index(id)
	if err != nil {
		return v, err
	}
	defer s.sweep(id)
	// The old source always exists under one of its two names.
	current, replaced := filepath.Join(s.projectsRoot, id), s.replacedSource(id)
	if err := durablefs.EnsureDirectory(current); err != nil {
		return v, err
	}
	if err := os.Rename(current, replaced); err != nil {
		return v, err
	}
	err = os.Rename(next, current)
	if err == nil {
		err = errors.Join(durablefs.SyncDirectory(parent), durablefs.SyncDirectory(s.projectsRoot))
	}
	published := false
	if err == nil {
		v, err = s.publishFiles(ctx, v, filepath.Dir(app), filepath.Base(app), nil)
		published = err == nil
	}
	if err == nil && record != nil {
		err = record(v)
	}
	if err != nil {
		if published {
			err = errors.Join(err, s.restoreBuilds(id, before))
		}
		return v, errors.Join(err, s.settleSource(id))
	}
	// This rename marks the replacement as finished.
	if err := os.Rename(replaced, s.PreviousSource(id)+".new"); err != nil {
		slog.Error("keep the previous App source", "app", id, "error", err)
		return v, nil
	}
	if err := s.settleSource(id); err != nil {
		slog.Error("keep the previous App source", "app", id, "error", err)
	}
	return v, nil
}

// settleSource completes a finished replacement and undoes an interrupted one.
func (s *Store) settleSource(id string) error {
	previous, replaced, current := s.PreviousSource(id), s.replacedSource(id), filepath.Join(s.projectsRoot, id)
	if _, err := os.Lstat(previous + ".new"); err == nil {
		if err := errors.Join(os.RemoveAll(previous), os.Rename(previous+".new", previous)); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(replaced); err != nil {
		return nil
	}
	if err := os.RemoveAll(current); err != nil {
		return err
	}
	return errors.Join(os.Rename(replaced, current), durablefs.SyncDirectory(filepath.Dir(replaced)), durablefs.SyncDirectory(s.projectsRoot))
}

// settleSources runs before anything can edit a source or publish again. It also
// removes files that a publication stored before the Host stopped.
func (s *Store) settleSources() {
	folders, _ := os.ReadDir(s.appRoot)
	for _, folder := range folders {
		if !validID(folder.Name()) {
			continue
		}
		if err := errors.Join(s.settleSource(folder.Name()), s.settleUndo(folder.Name())); err != nil {
			slog.Error("restore an App source", "app", folder.Name(), "error", err)
		}
		copies, _ := filepath.Glob(filepath.Join(s.appRoot, folder.Name(), "source-*"))
		for _, copied := range copies {
			_ = os.RemoveAll(copied)
		}
		s.sweep(folder.Name())
	}
}
