package apps

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func (s *Store) ImportWorkspaceAsset(ctx context.Context, id, workspace, path string) (Asset, error) {
	if filepath.IsAbs(path) {
		var e error
		path, e = filepath.Rel(workspace, path)
		if e != nil {
			return Asset{}, e
		}
	}
	root, e := os.OpenRoot(workspace)
	if e != nil {
		return Asset{}, e
	}
	defer root.Close()
	f, e := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if e != nil {
		return Asset{}, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		return Asset{}, ErrInvalid
	}
	return s.ImportAsset(ctx, id, filepath.Base(path), f)
}
func (s *Store) ExportAsset(ctx context.Context, id, key, workspace, path string) error {
	if _, e := s.Asset(ctx, id, key); e != nil {
		return e
	}
	if filepath.IsAbs(path) {
		var e error
		path, e = filepath.Rel(workspace, path)
		if e != nil {
			return e
		}
	}
	root, e := os.OpenRoot(workspace)
	if e != nil {
		return e
	}
	defer root.Close()
	if e = root.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	out, e := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	f, e := os.Open(s.assetFile(id, key, "original"))
	if e != nil {
		out.Close()
		return e
	}
	defer f.Close()
	_, e = io.Copy(out, f)
	return errors.Join(e, out.Sync(), out.Close())
}
