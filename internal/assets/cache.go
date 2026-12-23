// Package assets caches published display-resource archives outside account storage.
package assets

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxArchive = 128 << 20
const maxExtracted = 512 << 20

type Cache struct {
	Root string
	mu   sync.Mutex
}

func New(kind string) *Cache {
	return &Cache{Root: filepath.Join(os.TempDir(), "kami", "assets", kind)}
}

func key(address string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(address))) }

// Retain removes obsolete bundles. Catalogs, not account records, determine
// which resource archives are useful; deleting this entire cache is also safe.
func (c *Cache) Retain(addresses []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keep := map[string]bool{}
	for _, address := range addresses {
		if address != "" {
			keep[key(address)] = true
		}
	}
	entries, _ := os.ReadDir(c.Root)
	for _, entry := range entries {
		if entry.IsDir() && len(entry.Name()) == 64 && !keep[entry.Name()] {
			_ = os.RemoveAll(filepath.Join(c.Root, entry.Name()))
		}
	}
}

// Open downloads a complete archive only on a cache miss. A single lock keeps
// concurrent icon/screenshot requests from downloading the same bundle twice.
// Incomplete downloads/extractions never become visible and may be retried.
func (c *Cache) Open(ctx context.Context, client *http.Client, address, name string) (*os.File, error) {
	if !fs.ValidPath(name) || strings.Contains(name, "\\") || name == "." {
		return nil, errors.New("invalid asset path")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir := filepath.Join(c.Root, key(address))
	if _, err := os.Stat(filepath.Join(dir, "ready")); err != nil {
		if err := c.download(ctx, client, address, dir); err != nil {
			return nil, err
		}
	}
	return os.Open(filepath.Join(dir, "files", filepath.FromSlash(name)))
}

func (c *Cache) download(ctx context.Context, client *http.Client, address, dest string) error {
	if err := os.MkdirAll(c.Root, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(c.Root, ".download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	if client == nil {
		client = http.DefaultClient
	}
	assetClient := *client
	assetClient.Timeout = 2 * time.Minute
	res, err := assetClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > maxArchive {
		return fmt.Errorf("asset archive unavailable or too large: HTTP %d", res.StatusCode)
	}
	archive := filepath.Join(stage, "assets.zip")
	f, err := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(res.Body, maxArchive+1))
	if err := errors.Join(copyErr, f.Close()); err != nil {
		return err
	}
	if n > maxArchive {
		return errors.New("asset archive exceeds 128 MiB")
	}
	if err := extract(ctx, archive, filepath.Join(stage, "files")); err != nil {
		return err
	}
	if err := os.Remove(archive); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "ready"), nil, 0600); err != nil {
		return err
	}
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	return os.Rename(stage, dest)
}

func extract(ctx context.Context, archive, dest string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	if len(z.File) == 0 || len(z.File) > 8192 {
		return errors.New("invalid asset archive file count")
	}
	var total int64
	for _, entry := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := strings.TrimSuffix(entry.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, "\\") || (!entry.Mode().IsRegular() && !entry.FileInfo().IsDir()) {
			return errors.New("invalid asset archive entry")
		}
		target := filepath.Join(dest, filepath.FromSlash(name))
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0700); err != nil {
				return err
			}
			continue
		}
		if entry.UncompressedSize64 > uint64(maxExtracted-total) {
			return errors.New("asset archive exceeds 512 MiB extracted")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		in, err := entry.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			in.Close()
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(in, maxExtracted-total+1))
		err = errors.Join(copyErr, in.Close(), out.Close())
		total += n
		if err != nil {
			return err
		}
		if total > maxExtracted {
			return errors.New("asset archive exceeds 512 MiB extracted")
		}
	}
	return nil
}

// Serve preserves browser/native-player HEAD, Range and conditional requests
// while reading local files. The source URL identifies an immutable Release.
func (c *Cache) Serve(w http.ResponseWriter, r *http.Request, client *http.Client, address, name string) error {
	f, err := c.Open(r.Context(), client, address, name)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("asset is not a regular file")
	}
	w.Header().Set("ETag", `"`+key(address+"#"+name)+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, info.ModTime(), f)
	return nil
}
