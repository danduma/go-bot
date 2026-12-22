package spaces

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/google/uuid"
	"go-bot/internal/durablefs"
	"golang.org/x/net/html"
)

const MaxApplicationBytes int64 = 512 << 20
const MaxApplicationFiles = 4096
const MaxEntryBytes = 2 << 20

type Application struct {
	HTML string `json:"html"`
}

func (s *Store) currentPath(id string) string { return filepath.Join(s.appRoot, id, "current") }
func (s *Store) applicationMetadata(v *Space) {
	v.ProjectPath = filepath.Join(s.projectsRoot, v.ID)
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	info, err := os.Stat(filepath.Join(s.currentPath(v.ID), "files", "index.html"))
	v.Published = err == nil && info.Mode().IsRegular()
	if v.Published {
		updated := info.ModTime().UTC().Format(timestampLayout)
		if updated > v.UpdatedAt {
			v.UpdatedAt = updated
		}
	}
}

// PublishFiles accepts an already-built static application. It neither compiles
// code nor installs packages, and it never imports its files as SDK uploads.
func (s *Store) PublishFiles(ctx context.Context, id, workspace, output string) (Space, error) {
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	v, err := s.Get(ctx, id)
	if err != nil {
		return v, err
	}
	return s.publishFiles(ctx, v, workspace, output)
}

func (s *Store) publishFiles(ctx context.Context, v Space, workspace, output string) (Space, error) {
	id := v.ID
	var err error
	if filepath.IsAbs(output) {
		output, err = filepath.Rel(workspace, output)
		if err != nil {
			return v, err
		}
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return v, err
	}
	defer root.Close()
	app, err := root.OpenRoot(output)
	if err != nil {
		return v, fmt.Errorf("publish needs a built application directory: %w", err)
	}
	defer app.Close()
	entry, err := app.OpenFile("index.html", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return v, fmt.Errorf("application needs index.html: %w", err)
	}
	info, err := entry.Stat()
	entry.Close()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > MaxEntryBytes {
		return v, ErrInvalid
	}
	parent := filepath.Join(s.appRoot, id)
	if err = durablefs.EnsureDirectory(parent); err != nil {
		return v, err
	}
	dir, err := os.MkdirTemp(parent, "app-")
	if err != nil {
		return v, err
	}
	installed := false
	defer func() {
		if !installed {
			os.RemoveAll(dir)
		}
	}()
	if err = copyApplication(ctx, app, filepath.Join(dir, "files")); err != nil {
		return v, err
	}
	if err = durablefs.SyncDirectory(dir); err != nil {
		return v, err
	}
	if err = ctx.Err(); err != nil {
		return v, err
	}
	s.appMu.Lock()
	old, _ := os.Readlink(s.currentPath(id))
	link := filepath.Join(parent, ".publish-"+uuid.NewString())
	err = os.Symlink(filepath.Base(dir), link)
	if err == nil {
		err = os.Rename(link, s.currentPath(id))
	}
	os.Remove(link)
	if err == nil {
		installed = true
		err = durablefs.SyncDirectory(parent)
	}
	if installed && err != nil {
		var restoreErr error
		if old == "" {
			restoreErr = os.Remove(s.currentPath(id))
		} else {
			restore := filepath.Join(parent, ".restore-"+uuid.NewString())
			restoreErr = os.Symlink(old, restore)
			if restoreErr == nil {
				restoreErr = os.Rename(restore, s.currentPath(id))
			}
			_ = os.Remove(restore)
		}
		if restoreErr == nil {
			installed = false
			restoreErr = durablefs.SyncDirectory(parent)
		}
		err = errors.Join(err, restoreErr)
	}
	if installed && err == nil && old != "" && filepath.Base(old) == old && strings.HasPrefix(old, "app-") {
		_ = os.RemoveAll(filepath.Join(parent, old))
	}

	s.appMu.Unlock()
	if err != nil {
		return v, err
	}
	s.applicationMetadata(&v)
	return v, nil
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
	_, err := s.Get(ctx, id)
	if err != nil {
		return Application{}, err
	}
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	raw, err := os.ReadFile(filepath.Join(s.currentPath(id), "files", "index.html"))
	if errors.Is(err, os.ErrNotExist) {
		return Application{}, ErrNotFound
	}
	if err != nil {
		return Application{}, err
	}
	doc, err := applicationDocument(string(raw))
	return Application{HTML: doc}, err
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
	mux.HandleFunc("GET /v1/spaces/{id}/application", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.Application(r.Context(), r.PathValue("id"))
		respond(w, v, e)
	})
	// Account routing in the URL path survives relative module/model/CSS loads.
	mux.HandleFunc("GET /v1/spaces/{id}/app/{account}/{file...}", s.serveApplicationFile)
}

// isolateDocument keeps author files that a browser can open as a page from
// running in the Controller's origin.
func isolateDocument(w http.ResponseWriter, kind string) {
	switch strings.TrimSpace(strings.SplitN(kind, ";", 2)[0]) {
	case "text/html", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml":
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
}

func (s *Store) serveApplicationFile(w http.ResponseWriter, r *http.Request) {
	id, name := r.PathValue("id"), r.PathValue("file")
	_, err := s.Get(r.Context(), id)
	if err != nil || !fs.ValidPath(name) || strings.Contains(name, "\\") {
		http.NotFound(w, r)
		return
	}
	s.appMu.RLock()
	root, err := os.OpenRoot(filepath.Join(s.currentPath(id), "files"))
	if err != nil {
		s.appMu.RUnlock()
		http.NotFound(w, r)
		return
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	root.Close()
	s.appMu.RUnlock()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	kind := mime.TypeByExtension(filepath.Ext(name))
	if kind == "" {
		kind = "application/octet-stream"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, info.ModTime().UnixNano(), info.Size()))
	// Keep directly opened documents from gaining the Controller's origin.
	// A document policy on JS responses also becomes a Worker's execution policy
	// and blocks its imports/WASM. Non-document resources use the app's policy.
	isolateDocument(w, kind)
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func (s *Store) ExportApplication(ctx context.Context, id, workspace, target string) error {
	if _, err := s.Application(ctx, id); err != nil {
		return err
	}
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
	if !fs.ValidPath(filepath.ToSlash(target)) || target == "." {
		return ErrInvalid
	}
	if _, err = root.Stat(target); !errors.Is(err, os.ErrNotExist) {
		return ErrConflict
	}
	if err = root.MkdirAll(target, 0700); err != nil {
		return err
	}
	destination, err := root.OpenRoot(target)
	if err != nil {
		return err
	}
	defer destination.Close()
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	source, err := os.OpenRoot(filepath.Join(s.currentPath(id), "files"))
	if err != nil {
		return err
	}
	defer source.Close()
	return copyApplication(ctx, source, destination.Name())
}
