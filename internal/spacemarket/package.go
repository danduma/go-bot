package spacemarket

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"kami/internal/spaces"
)

const maxPackageBytes int64 = 1 << 30

// extract accepts only the project/ and app/ transport folders. Extraction is
// bounded and never follows symlinks, traverses parents or runs package scripts.
func extract(ctx context.Context, archive, target string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	if len(z.File) > 2*spaces.MaxApplicationFiles+1024 {
		return errors.New("too many package entries")
	}
	seen := map[string]bool{}
	var total int64
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := strings.TrimSuffix(f.Name, "/")
		clean := path.Clean(name)
		prefix, _, _ := strings.Cut(name, "/")
		if name != clean || name == "" || strings.ContainsAny(name, "\\\x00") || (prefix != "project" && prefix != "app") || seen[name] || (f.Mode()&os.ModeSymlink != 0) {
			return fmt.Errorf("invalid package path %q", name)
		}
		seen[name] = true
		dest := filepath.Join(target, filepath.FromSlash(name))
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dest, 0700); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			return errors.New("package contains a special file")
		}
		if f.UncompressedSize64 > uint64(maxPackageBytes) {
			return errors.New("package file too large")
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return err
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600|f.Mode().Perm()&0111)
		if err != nil {
			in.Close()
			return err
		}
		n, e := io.Copy(out, io.LimitReader(in, maxPackageBytes-total+1))
		total += n
		err = errors.Join(e, out.Close(), in.Close())
		if err != nil {
			return err
		}
		if total > maxPackageBytes {
			return errors.New("expanded package exceeds 1 GiB")
		}
	}
	for _, name := range []string{"project", "app"} {
		info, err := os.Stat(filepath.Join(target, name))
		if err != nil || !info.IsDir() {
			return fmt.Errorf("package needs %s/", name)
		}
	}
	return nil
}
