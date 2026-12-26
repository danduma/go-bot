package apps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	"kami/internal/approvals"
	"kami/internal/durablefs"
)

var ErrNothingToUndo = errors.New("app_nothing_to_undo")

// ErrBuildChanged: the build that should be undone is not the live one any more.
var ErrBuildChanged = errors.New("app_build_changed")

// KeptBuild is a build that the Host still has, with its source and a copy of the records.
type KeptBuild struct {
	ID          string `json:"id"`
	PublishedAt string `json:"publishedAt"`
	Live        bool   `json:"live,omitempty"`
	UndoneAt    string `json:"undoneAt,omitempty"`
	RecordsAt   string `json:"recordsAt"` // when the copy of the records was made
}

// Builds lists the kept builds, the live one first.
func (s *Store) Builds(ctx context.Context, id string) ([]KeptBuild, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	index, err := s.index(id)
	builds := []KeptBuild{}
	for i, kept := range index.Builds {
		builds = append(builds, KeptBuild{ID: kept.ID, PublishedAt: kept.PublishedAt, Live: i == 0, UndoneAt: kept.UndoneAt, RecordsAt: kept.Data.UpdatedAt})
	}
	return builds, err
}

// LastUndone returns the builds that were undone and are still kept, the latest first, and when
// that last happened.
func (s *Store) LastUndone(id string) (builds []string, at string, err error) {
	index, err := s.index(id)
	undone := slices.DeleteFunc(index.Builds, func(kept keptBuild) bool { return kept.UndoneAt == "" })
	slices.SortStableFunc(undone, func(a, b keptBuild) int { return strings.Compare(b.UndoneAt, a.UndoneAt) })
	for _, kept := range undone {
		builds = append(builds, kept.ID)
	}
	if len(undone) > 0 {
		at = undone[0].UndoneAt
	}
	return builds, at, err
}

// earlier is where the build is that an undo brings back, or -1.
func (x buildIndex) earlier() int {
	for i, kept := range x.Builds {
		if i > 0 && kept.UndoneAt == "" {
			return i
		}
	}
	return -1
}

// undo makes the earlier build live. The undone one stays behind it for the pages that are
// open, with the project as it was at that moment. Restoring is set until the files of the
// project are the earlier ones too.
func (x buildIndex) undo(at, source string) (after buildIndex, target keptBuild, err error) {
	to := x.earlier()
	if to < 0 {
		return x, target, ErrNothingToUndo
	}
	target = x.Builds[to]
	rest := slices.Delete(slices.Clone(x.Builds), to, to+1)
	rest[0].UndoneAt, rest[0].Source = at, source
	return buildIndex{Builds: append([]keptBuild{target}, rest...), Restoring: true}, target, nil
}

// Undo brings back the build before the live one, and its source, so that the next change does
// not build on the one that was undone. The records stay as they are. build is what the caller
// wants undone, or empty for the live one. by is who asked, if not the owner's own button.
func (s *Store) Undo(ctx context.Context, id, build string, by approvals.Origin) (App, error) {
	v, undone, err := s.undo(ctx, id, build)
	if err == nil && s.Undone != nil {
		s.Undone(context.WithoutCancel(ctx), v, undone, by)
	}
	return v, err
}

func (s *Store) undo(ctx context.Context, id, build string) (v App, undone string, err error) {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	if v, err = s.Get(ctx, id); err != nil {
		return v, "", err
	}
	if err := errors.Join(s.settleSource(id), s.settleUndo(id)); err != nil {
		return v, "", err
	}
	before, err := s.index(id)
	if err != nil {
		return v, "", err
	}
	if build != "" && build != before.live() {
		return v, "", ErrBuildChanged
	}
	if before.earlier() < 0 {
		return v, "", ErrNothingToUndo
	}
	defer s.sweep(id)
	if err := errors.Join(s.removePictures(id), durablefs.EnsureDirectory(filepath.Join(s.projectsRoot, id))); err != nil {
		return v, "", err
	}
	// Nothing that was edited since the last publication is lost: the undone build has it.
	source, err := s.keepSource(ctx, id)
	if err == nil {
		err = durablefs.SyncDirectory(s.blobRoot(id))
	}
	if err != nil {
		return v, "", err
	}
	after, target, err := before.undo(now(), source)
	if err != nil {
		return v, "", err
	}
	// From here on it is done or taken back, also if nobody waits for the answer any more.
	if err := s.restoreBuilds(id, after); err != nil {
		return v, "", errors.Join(err, s.restoreBuilds(id, before))
	}
	if err = s.restoreSource(id, target.Source); err == nil {
		err = s.settledUndo(id, after)
	}
	if err != nil {
		if back := s.restoreSource(id, source); back != nil {
			return v, "", errors.Join(err, back) // The next Open, publication or undo goes on.
		}
		return v, "", errors.Join(err, s.restoreBuilds(id, before))
	}
	v, err = s.Get(context.WithoutCancel(ctx), id)
	return v, before.live(), err
}

// settleUndo finishes an undo that was interrupted. It needs the App's project for itself.
func (s *Store) settleUndo(id string) error {
	index, err := s.index(id)
	if err != nil || !index.Restoring {
		return err
	}
	if err := s.restoreSource(id, index.Builds[0].Source); err != nil {
		return err
	}
	return s.settledUndo(id, index)
}

func (s *Store) settledUndo(id string, index buildIndex) error {
	s.appMu.Lock()
	defer s.appMu.Unlock()
	index.Restoring = false
	return s.writeIndex(id, index)
}

// restoreSource makes the project what a kept list says, and can be repeated. It changes the
// files in place, because a running CLI works in the folder. What keepSource leaves out,
// installed packages and Git's own files, stays.
func (s *Store) restoreSource(id, source string) error {
	files, err := s.sourceFiles(id, source)
	if err != nil {
		return err
	}
	folder := filepath.Join(s.projectsRoot, id)
	if err := durablefs.EnsureDirectory(folder); err != nil {
		return err
	}
	project, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer project.Close()
	missing, folders := map[string]sourceFile{}, map[string]bool{".": true}
	for _, file := range files {
		missing[file.Path] = file
		for parent := path.Dir(file.Path); parent != "."; parent = path.Dir(parent) {
			folders[parent] = true
		}
	}
	touched, extra := map[string]bool{}, []string{}
	err = fs.WalkDir(project.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if name != "." && errors.Is(walkErr, fs.ErrNotExist) {
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
		if d.Name() == "node_modules" || d.Name() == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		wanted, isFile := missing[name]
		if d.IsDir() {
			if folders[name] {
				return nil
			}
			if isFile {
				touched[path.Dir(name)] = true
				if err := project.RemoveAll(name); err != nil {
					return err
				}
				return fs.SkipDir
			}
			extra = append(extra, name)
			return nil
		}
		if isFile && sameSource(project, wanted, d) {
			delete(missing, name)
			return nil
		}
		touched[path.Dir(name)] = true
		if err := project.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, name := range slices.Backward(extra) {
		_ = project.Remove(name) // It stays if installed packages are in it.
	}
	for name, file := range missing {
		touched[path.Dir(name)] = true
		if err := s.restoreFile(id, project, file); err != nil {
			return err
		}
	}
	for name := range touched {
		if err := durablefs.SyncDirectory(filepath.Join(folder, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// sameSource tells whether a file of the project is what the list says already.
func sameSource(project *os.Root, wanted sourceFile, d fs.DirEntry) bool {
	if d.Type()&os.ModeSymlink != 0 {
		link, err := project.Readlink(wanted.Path)
		return err == nil && wanted.Link == link
	}
	if wanted.Link != "" || !d.Type().IsRegular() {
		return false
	}
	f, info, err := openRegular(project, wanted.Path)
	if err != nil {
		return false
	}
	defer f.Close()
	if info.Size() != wanted.Size || (info.Mode().Perm()&0100 != 0) != wanted.Executable {
		return false
	}
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	return err == nil && hex.EncodeToString(hash.Sum(nil)) == wanted.SHA256
}

func (s *Store) restoreFile(id string, project *os.Root, file sourceFile) error {
	if err := project.MkdirAll(path.Dir(file.Path), 0700); err != nil {
		return err
	}
	if file.Link != "" {
		return project.Symlink(file.Link, file.Path)
	}
	kept, err := os.Open(s.blobPath(id, file.SHA256))
	if err != nil {
		return err
	}
	defer kept.Close()
	mode := os.FileMode(0600)
	if file.Executable {
		mode = 0700
	}
	// No tool that watches the project sees half a file.
	next := path.Join(path.Dir(file.Path), ".kami-undo-"+uuid.NewString())
	out, err := project.OpenFile(next, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, kept)
	if err = errors.Join(err, out.Sync(), out.Close()); err == nil {
		err = project.Rename(next, file.Path)
	}
	if err != nil {
		return errors.Join(err, project.Remove(next))
	}
	return nil
}
