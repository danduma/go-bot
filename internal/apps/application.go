package apps

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/net/html"
	"kami/internal/durablefs"
)

const MaxApplicationBytes int64 = 512 << 20
const MaxApplicationFiles = 4096
const MaxEntryBytes = 2 << 20

type Application struct {
	HTML string `json:"html"`
}

// describe adds what the kept builds say about an App.
func (s *Store) describe(v *App, index buildIndex) {
	v.ProjectPath = filepath.Join(s.projectsRoot, v.ID)
	v.Build, v.Published = index.live(), index.live() != ""
	if v.Published && index.Builds[0].PublishedAt > v.UpdatedAt {
		v.UpdatedAt = index.Builds[0].PublishedAt
	}
	v.Undo = ""
	if earlier := index.earlier(); earlier > 0 {
		v.Undo = index.Builds[earlier].ID
	}
	for _, kept := range index.Builds {
		v.UpdatedAt = max(v.UpdatedAt, kept.UndoneAt)
	}
}
func (s *Store) applicationMetadata(v *App) error {
	v.Chat = ChatOf(v.ID)
	index, err := s.index(v.ID)
	s.describe(v, index)
	return err
}

// PublishFiles accepts an already-built static application. It neither compiles
// code nor installs packages, and it never imports its files as SDK uploads.
func (s *Store) PublishFiles(ctx context.Context, id, workspace, output string) (App, error) {
	// One at a time: the sweep would remove files that another one just stored.
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	v, err := s.Get(ctx, id)
	if err != nil {
		return v, err
	}
	if err := s.settleUndo(id); err != nil {
		return v, err
	}
	defer s.sweep(id)
	// Pictures of an earlier check must not become part of the project or the build.
	if err := s.removePictures(id); err != nil {
		return v, err
	}
	return s.publishFiles(ctx, v, workspace, output, func(build string) (App, error) { return s.checkStaged(ctx, v, build) })
}

// publishFiles leaves sweeping to the caller, who may have to take it back. Unless check
// is nil, it looks at the stored build before that goes live, and returns the App as it is
// afterwards.
func (s *Store) publishFiles(ctx context.Context, v App, workspace, output string, check func(build string) (App, error)) (App, error) {
	build, source, err := s.stage(ctx, v.ID, workspace, output)
	if err != nil {
		return v, err
	}
	if check != nil {
		if v, err = check(build); err != nil {
			return v, err
		}
	}
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	data, err := s.snapshotRecords(ctx, v.ID)
	if err != nil {
		return v, err
	}
	index, err := s.goLive(ctx, v.ID, build, source, data)
	if err != nil {
		return v, err
	}
	s.announce(v.ID, data.Revision)
	v.Position = data.Revision
	s.describe(&v, index)
	return v, nil
}

// stage stores a built directory and the App's source without publishing them.
func (s *Store) stage(ctx context.Context, id, workspace, output string) (build, source string, err error) {
	if filepath.IsAbs(output) {
		output, err = filepath.Rel(workspace, output)
		if err != nil {
			return "", "", err
		}
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return "", "", err
	}
	defer root.Close()
	app, err := root.OpenRoot(output)
	if err != nil {
		return "", "", fmt.Errorf("publish needs a built application directory: %w", err)
	}
	defer app.Close()
	entry, info, err := openRegular(app, "index.html")
	if err != nil {
		return "", "", fmt.Errorf("application needs index.html: %w", err)
	}
	entry.Close()
	if info.Size() == 0 || info.Size() > MaxEntryBytes {
		return "", "", ErrInvalid
	}
	if err = durablefs.EnsureDirectory(s.blobRoot(id)); err != nil {
		return "", "", err
	}
	if build, err = s.keepApplication(ctx, id, app); err != nil {
		return "", "", err
	}
	source, err = s.keepSource(ctx, id)
	return build, source, err
}
func copyApplication(ctx context.Context, source *os.Root, target string) error {
	var bytes, copied int64
	count := 0
	err := fs.WalkDir(source.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("application must contain regular files: %s", name)
		}
		dest := filepath.Join(target, filepath.FromSlash(name))
		if d.IsDir() {
			return os.MkdirAll(dest, 0700)
		}
		f, err := source.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return ErrInvalid
		}
		bytes += info.Size()
		count++
		if bytes > MaxApplicationBytes || count > MaxApplicationFiles {
			return fmt.Errorf("application exceeds %d bytes or %d files", MaxApplicationBytes, MaxApplicationFiles)
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600|info.Mode().Perm()&0111)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(f, MaxApplicationBytes-copied+1))
		copied += n
		err = copyErr
		if copied > MaxApplicationBytes {
			err = errors.Join(err, ErrInvalid)
		}
		return errors.Join(err, out.Sync(), out.Close())
	})
	if err != nil {
		return err
	}
	return filepath.WalkDir(target, func(name string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return durablefs.SyncDirectory(name)
		}
		return nil
	})
}
func (s *Store) Application(ctx context.Context, id string) (Application, error) {
	v, err := s.Get(ctx, id)
	if err != nil {
		return Application{}, err
	}
	page, err := s.livePage(&v)
	if err == nil && !v.Published {
		err = ErrNotFound
	}
	return Application{HTML: page}, err
}

// livePage returns the live build's entry and describes the App by that same
// build. A draft has no page.
func (s *Store) livePage(v *App) (string, error) {
	raw, err := func() ([]byte, error) {
		s.appMu.RLock()
		defer s.appMu.RUnlock()
		index, err := s.readIndex(v.ID)
		if err != nil {
			return nil, err
		}
		s.describe(v, index)
		if !v.Published {
			return nil, nil
		}
		build, err := s.readBuild(v.ID, v.Build)
		if err != nil {
			return nil, err
		}
		entry := slices.IndexFunc(build.Files, func(file File) bool { return file.Path == "index.html" })
		if entry < 0 {
			return nil, ErrNotFound
		}
		return os.ReadFile(s.blobPath(v.ID, build.Files[entry].SHA256))
	}()
	if err != nil || raw == nil {
		return "", err
	}
	return applicationDocument(string(raw))
}

// Inject only the platform runtime. All application JS/CSS/assets remain ordinary
// files generated by the author's build tool.
func applicationDocument(source string) (string, error) {
	doc, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return "", err
	}
	var head *html.Node
	var find func(*html.Node)
	find = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "head" {
			head = n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	if head == nil {
		return "", ErrInvalid
	}
	runtime := &html.Node{Type: html.ElementNode, Data: "script"}
	runtime.AppendChild(&html.Node{Type: html.TextNode, Data: bridgeJS + mediaRuntime})
	head.InsertBefore(runtime, head.FirstChild)
	var out strings.Builder
	err = html.Render(&out, doc)
	return out.String(), err
}
func (s *Store) applicationRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/apps/{id}/application", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.Application(r.Context(), r.PathValue("id"))
		respond(w, v, e)
	})
}

// ExportApplication saves the same complete ZIP offered by the HTTP export.
func (s *Store) ExportApplication(ctx context.Context, id, workspace, target string) error {
	if filepath.IsAbs(target) {
		var err error
		target, err = filepath.Rel(workspace, target)
		if err != nil {
			return err
		}
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	// The destination may be inside source/. Stage outside it so the archive
	// cannot read itself as it grows.
	staged, err := os.CreateTemp("", "kami-app-export-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	defer staged.Close()
	if err := s.ExportRecords(ctx, id, staged); err != nil {
		return err
	}
	if _, err := staged.Seek(0, 0); err != nil {
		return err
	}
	out, err := root.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, staged)
	return errors.Join(err, out.Sync(), out.Close())
}
