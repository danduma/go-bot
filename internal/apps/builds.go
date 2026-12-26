package apps

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"kami/internal/durablefs"
)

// Each App keeps its builds in two places below apps/<id>:
//
//	builds.json      the kept builds, the live one first
//	blobs/<sha256>   every file, list of files and copy of the data, stored once
//
// Blobs are written first. Replacing builds.json then makes a build live in one
// step, so a publication that stops halfway leaves only blobs that nothing uses.

// keptBuilds is how many builds stay available for open pages and for undo.
const keptBuilds = 10

type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Build is a fixed set of files. Its ID is the SHA-256 of their list, so the
// same files always make the same build.
type Build struct {
	ID    string `json:"id"`
	Bytes int64  `json:"bytes"`
	Files []File `json:"files"`
}

type sourceFile struct {
	File
	Executable bool   `json:"executable,omitempty"`
	Link       string `json:"link,omitempty"`
}

type keptBuild struct {
	ID          string `json:"id"`
	PublishedAt string `json:"publishedAt"`
	// Source is the blob that lists the project's files when it was published.
	Source string   `json:"source"`
	Data   dataCopy `json:"data"`
	// UndoneAt is set when the owner took the build back. Undo passes over it.
	UndoneAt string `json:"undoneAt,omitempty"`
}

type dataCopy struct {
	Revision  int64  `json:"revision"`
	UpdatedAt string `json:"updatedAt"`
	SHA256    string `json:"sha256"`
}

type buildIndex struct {
	Builds []keptBuild `json:"builds"`
	// Restoring is set while an undo puts back the source of the live build.
	Restoring bool `json:"restoring,omitempty"`
}

func (x buildIndex) live() string {
	if len(x.Builds) == 0 {
		return ""
	}
	return x.Builds[0].ID
}

// published names what is live: the build and the source that was saved with it.
func (x buildIndex) published() string {
	if len(x.Builds) == 0 {
		return ""
	}
	return x.Builds[0].ID + "/" + x.Builds[0].Source
}

func (x buildIndex) has(build string) bool {
	return slices.ContainsFunc(x.Builds, func(kept keptBuild) bool { return kept.ID == build })
}

// publish puts a build first, which makes it live and the last to be removed.
func (x buildIndex) publish(next keptBuild) buildIndex {
	builds := []keptBuild{next}
	for _, kept := range x.Builds {
		if kept.ID != next.ID && len(builds) < keptBuilds {
			builds = append(builds, kept)
		}
	}
	return buildIndex{Builds: builds}
}

func (s *Store) indexPath(id string) string     { return filepath.Join(s.appRoot, id, "builds.json") }
func (s *Store) blobRoot(id string) string      { return filepath.Join(s.appRoot, id, "blobs") }
func (s *Store) blobPath(id, sum string) string { return filepath.Join(s.blobRoot(id), sum) }

func (s *Store) readIndex(id string) (buildIndex, error) {
	var index buildIndex
	raw, err := os.ReadFile(s.indexPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return index, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &index)
	}
	return index, err
}

// writeIndex needs appMu.
func (s *Store) writeIndex(id string, index buildIndex) error {
	path := s.indexPath(id)
	if len(index.Builds) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return durablefs.SyncDirectory(filepath.Dir(path))
	}
	raw, err := json.Marshal(index)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = os.Rename(path+".new", path); err != nil {
		return err
	}
	return durablefs.SyncDirectory(filepath.Dir(path))
}

// keepBlob stores content under its hash. The caller syncs the directory.
func (s *Store) keepBlob(id string, content io.Reader) (sum string, size int64, err error) {
	f, err := os.CreateTemp(s.blobRoot(id), ".new-")
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(f.Name())
	hash := sha256.New()
	size, err = io.Copy(io.MultiWriter(f, hash), content)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return "", 0, err
	}
	sum = hex.EncodeToString(hash.Sum(nil))
	return sum, size, os.Rename(f.Name(), s.blobPath(id, sum))
}

func (s *Store) keepJSON(id string, value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum, _, err := s.keepBlob(id, bytes.NewReader(raw))
	return sum, err
}

func (s *Store) readJSON(id, sum string, into any) error {
	raw, err := os.ReadFile(s.blobPath(id, sum))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

func openRegular(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = ErrInvalid
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// keepFile stores one file unless its content is already there.
func (s *Store) keepFile(id, name string, f *os.File, size int64) (File, error) {
	hash := sha256.New()
	read, err := io.Copy(hash, io.LimitReader(f, size))
	if err != nil {
		return File{}, err
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	if _, err = os.Stat(s.blobPath(id, sum)); err == nil {
		return File{Path: name, Size: read, SHA256: sum}, nil
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return File{}, err
	}
	// The file may have changed since the first read, so the copy's hash counts.
	sum, read, err = s.keepBlob(id, io.LimitReader(f, size))
	return File{Path: name, Size: read, SHA256: sum}, err
}

// keepApplication stores a built directory and returns its build ID.
func (s *Store) keepApplication(ctx context.Context, id string, app *os.Root) (string, error) {
	files := []File{}
	var total int64
	err := fs.WalkDir(app.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if err := errors.Join(walkErr, ctx.Err()); err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("application must contain regular files: %s", name)
		}
		if d.IsDir() {
			return nil
		}
		// The list is JSON, which would change the name and so lose the file.
		if !utf8.ValidString(name) {
			return fmt.Errorf("application file names must be UTF-8: %q", name)
		}
		f, info, err := openRegular(app, name)
		if err != nil {
			return err
		}
		defer f.Close()
		total += info.Size()
		if total > MaxApplicationBytes || len(files) == MaxApplicationFiles {
			return fmt.Errorf("application exceeds %d bytes or %d files", MaxApplicationBytes, MaxApplicationFiles)
		}
		file, err := s.keepFile(id, name, f, info.Size())
		files = append(files, file)
		return err
	})
	if err != nil {
		return "", err
	}
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	return s.keepJSON(id, files)
}

// keepSource stores the App's project. Installed packages and Git's own files
// are left out: the first can be installed again, the second is a history itself.
func (s *Store) keepSource(ctx context.Context, id string) (string, error) {
	project, err := os.OpenRoot(filepath.Join(s.projectsRoot, id))
	if err != nil {
		return "", err
	}
	defer project.Close()
	files := []sourceFile{}
	err = fs.WalkDir(project.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		// Tools may be working in the project, so a file can go at any moment.
		if name != "." && errors.Is(walkErr, fs.ErrNotExist) {
			return nil
		}
		if err := errors.Join(walkErr, ctx.Err()); err != nil {
			return err
		}
		if d.Name() == "node_modules" || d.Name() == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			link, err := project.Readlink(name)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			files = append(files, sourceFile{File: File{Path: name}, Link: link})
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, info, err := openRegular(project, name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer f.Close()
		file, err := s.keepFile(id, name, f, info.Size())
		files = append(files, sourceFile{File: file, Executable: info.Mode().Perm()&0100 != 0})
		return err
	})
	if err != nil {
		return "", err
	}
	return s.keepJSON(id, files)
}

func (s *Store) sourceFiles(id, source string) ([]sourceFile, error) {
	var files []sourceFile
	err := s.readJSON(id, source, &files)
	return files, err
}

// goLive publishes stored files with a copy of the current data. Unless the App
// is still being installed, it needs changeMu, so that the data cannot change
// before the build is announced.
func (s *Store) goLive(ctx context.Context, id, build, source string, data recordSnapshot) (buildIndex, error) {
	if data.Value == nil {
		var err error
		data, err = emptyRecordSnapshot(ctx)
		if err != nil {
			return buildIndex{}, err
		}
	}
	sum, _, err := s.keepBlob(id, bytes.NewReader(data.Value))
	if err == nil {
		err = durablefs.SyncDirectory(s.blobRoot(id))
	}
	if err = errors.Join(err, ctx.Err()); err != nil {
		return buildIndex{}, err
	}
	s.appMu.Lock()
	defer s.appMu.Unlock()
	before, err := s.readIndex(id)
	if err != nil {
		return before, err
	}
	after := before.publish(keptBuild{ID: build, PublishedAt: now(), Source: source, Data: dataCopy{data.Revision, data.UpdatedAt, sum}})
	if err = s.writeIndex(id, after); err != nil {
		return before, errors.Join(err, s.writeIndex(id, before))
	}
	return after, nil
}

// restoreBuilds makes other kept builds the current ones: those from before a publication that
// is taken back, or those of an undo.
func (s *Store) restoreBuilds(id string, before buildIndex) error {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	s.appMu.Lock()
	err := s.writeIndex(id, before)
	s.appMu.Unlock()
	// The request may be over by now, and clients must still hear about it.
	data, dataErr := s.snapshotRecords(context.Background(), id)
	if dataErr != nil {
		s.emit(Change{})
		return errors.Join(err, dataErr)
	}
	s.announce(id, data.Revision)
	return err
}

func (s *Store) index(id string) (buildIndex, error) {
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	return s.readIndex(id)
}

// readBuild reads the list of a kept build. It needs appMu.
func (s *Store) readBuild(id, build string) (Build, error) {
	s.listsMu.Lock()
	defer s.listsMu.Unlock()
	if known, ok := s.lists[id][build]; ok {
		return known, nil
	}
	v := Build{ID: build}
	if err := s.readJSON(id, build, &v.Files); err != nil {
		return v, err
	}
	for _, file := range v.Files {
		v.Bytes += file.Size
	}
	if s.lists[id] == nil {
		s.lists[id] = map[string]Build{}
	}
	s.lists[id][build] = v
	return v, nil
}

// Build lists the files of a kept build, or of the live one without a build ID.
func (s *Store) Build(ctx context.Context, id, build string) (Build, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return Build{}, err
	}
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	index, err := s.readIndex(id)
	if err != nil {
		return Build{}, err
	}
	if build == "" {
		build = index.live()
	}
	if !index.has(build) {
		return Build{}, ErrNotFound
	}
	return s.readBuild(id, build)
}

// openBuildFile opens a file of any kept build. An open file stays readable
// when its build is removed.
func (s *Store) openBuildFile(ctx context.Context, id, build, name string) (*os.File, File, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, File{}, err
	}
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	index, err := s.readIndex(id)
	if err != nil {
		return nil, File{}, err
	}
	if !index.has(build) {
		return nil, File{}, ErrNotFound
	}
	list, err := s.readBuild(id, build)
	if err != nil {
		return nil, File{}, err
	}
	at, found := slices.BinarySearchFunc(list.Files, name, func(file File, name string) int { return strings.Compare(file.Path, name) })
	if !found {
		return nil, File{}, ErrNotFound
	}
	f, err := os.Open(s.blobPath(id, list.Files[at].SHA256))
	return f, list.Files[at], err
}

// sweep removes blobs that no kept build uses. Nothing may be publishing this App.
func (s *Store) sweep(id string) {
	if err := s.sweepBlobs(id); err != nil {
		slog.Error("remove unused App files", "app", id, "error", err)
	}
}

func (s *Store) sweepBlobs(id string) error {
	entries, err := os.ReadDir(s.blobRoot(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	index, err := s.readIndex(id)
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, kept := range index.Builds {
		used[kept.ID], used[kept.Source], used[kept.Data.SHA256] = true, true, true
		build, err := s.readBuild(id, kept.ID)
		if err != nil {
			return err
		}
		for _, file := range build.Files {
			used[file.SHA256] = true
		}
		source, err := s.sourceFiles(id, kept.Source)
		if err != nil {
			return err
		}
		for _, file := range source {
			used[file.SHA256] = true
		}
	}
	for _, entry := range entries {
		if !used[entry.Name()] {
			err = errors.Join(err, os.Remove(s.blobPath(id, entry.Name())))
		}
	}
	s.listsMu.Lock()
	defer s.listsMu.Unlock()
	for build := range s.lists[id] {
		if !index.has(build) {
			delete(s.lists[id], build)
		}
	}
	return err
}
