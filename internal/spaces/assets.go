package spaces

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	stddraw "image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"kami/harness/attachments"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const MaxAssetBytes int64 = 200 << 20
const MaxImageBytes int64 = 50 << 20

var ErrAssetTooLarge = errors.New("space_media_too_large")

type Asset struct {
	ID           string `json:"id"`
	SpaceID      string `json:"spaceId"`
	Name         string `json:"name"`
	MIME         string `json:"mime"`
	Bytes        int64  `json:"bytes"`
	SHA256       string `json:"sha256"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	DurationMS   int64  `json:"durationMs"`
	Status       string `json:"status"`
	Error        string `json:"error,omitempty"`
	HasThumbnail bool   `json:"hasThumbnail"`
	HasPlayback  bool   `json:"hasPlayback"`
	CreatedAt    string `json:"createdAt"`
}

const assetColumns = "id,space_id,name,mime,bytes,sha256,width,height,duration_ms,status,error,has_thumbnail,has_playback,created_at"

func scanAsset(row interface{ Scan(...any) error }) (Asset, error) {
	var a Asset
	e := row.Scan(&a.ID, &a.SpaceID, &a.Name, &a.MIME, &a.Bytes, &a.SHA256, &a.Width, &a.Height, &a.DurationMS, &a.Status, &a.Error, &a.HasThumbnail, &a.HasPlayback, &a.CreatedAt)
	if errors.Is(e, sql.ErrNoRows) {
		e = ErrNotFound
	}
	return a, e
}
func (s *Store) Asset(ctx context.Context, spaceID, id string) (Asset, error) {
	return scanAsset(s.db.QueryRowContext(ctx, "SELECT "+assetColumns+" FROM assets WHERE space_id=? AND id=?", spaceID, id))
}

type AssetPage struct {
	Assets        []Asset `json:"assets"`
	TotalBytes    int64   `json:"totalBytes"`
	NextOffset    *int    `json:"nextOffset,omitempty"`
	MaxFileBytes  int64   `json:"maxFileBytes"`
	MaxImageBytes int64   `json:"maxImageBytes"`
}

func (s *Store) Assets(ctx context.Context, id string, offset int) (AssetPage, error) {
	p := AssetPage{Assets: []Asset{}, MaxFileBytes: MaxAssetBytes, MaxImageBytes: MaxImageBytes}
	_, e := s.Get(ctx, id)
	if e != nil {
		return p, e
	}
	if offset < 0 {
		return p, ErrInvalid
	}
	rows, e := s.db.QueryContext(ctx, "SELECT "+assetColumns+" FROM assets WHERE space_id=? ORDER BY created_at,id LIMIT 101 OFFSET ?", id, offset)
	if e != nil {
		return p, e
	}
	for rows.Next() {
		a, e := scanAsset(rows)
		if e != nil {
			rows.Close()
			return p, e
		}
		p.Assets = append(p.Assets, a)
	}
	e = errors.Join(rows.Err(), rows.Close())
	if e != nil {
		return p, e
	}
	if len(p.Assets) > 100 {
		p.Assets = p.Assets[:100]
		next := offset + 100
		p.NextOffset = &next
	}
	// Include derivatives, not only original byte counts.
	_ = filepath.WalkDir(filepath.Join(s.assetRoot, id), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, e := d.Info(); e == nil {
				p.TotalBytes += info.Size()
			}
		}
		return nil
	})
	return p, nil
}
func (s *Store) assetFile(spaceID, id, variant string) string {
	return filepath.Join(s.assetRoot, spaceID, id, variant)
}
func (s *Store) ImportAsset(ctx context.Context, id, name string, r io.Reader) (Asset, error) {
	_, e := s.Get(ctx, id)
	if e != nil {
		return Asset{}, e
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || len(name) > 255 || strings.ContainsRune(name, 0) {
		return Asset{}, ErrInvalid
	}
	tempRoot := filepath.Join(s.assetRoot, ".uploads")
	if e = os.MkdirAll(tempRoot, 0700); e != nil {
		return Asset{}, e
	}
	f, e := os.CreateTemp(tempRoot, "*.part")
	if e != nil {
		return Asset{}, e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, MaxAssetBytes+1))
	if e == nil {
		e = f.Sync()
	}
	e = errors.Join(e, f.Close())
	if e != nil {
		return Asset{}, e
	}
	if n > MaxAssetBytes {
		return Asset{}, ErrAssetTooLarge
	}
	if n == 0 {
		return Asset{}, ErrInvalid
	}
	if e = ctx.Err(); e != nil {
		return Asset{}, e
	}
	content, e := os.Open(tmp)
	if e != nil {
		return Asset{}, e
	}
	header := make([]byte, 512)
	read, _ := content.Read(header)
	content.Close()
	kind := http.DetectContentType(header[:read])
	ext := strings.ToLower(filepath.Ext(name))
	if strings.HasPrefix(kind, "text/") || kind == "application/octet-stream" {
		if known := mime.TypeByExtension(ext); known != "" {
			kind = strings.Split(known, ";")[0]
		}
	}
	if strings.HasPrefix(kind, "image/") && n > MaxImageBytes {
		return Asset{}, ErrAssetTooLarge
	}
	// Upload bytes outside the lock; recheck existence before creating any
	// Space-owned paths so an upload cannot resurrect a deleted Space.
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	_, e = s.Get(ctx, id)
	if e != nil {
		return Asset{}, e
	}
	digest := hex.EncodeToString(h.Sum(nil))
	existing, e := scanAsset(s.db.QueryRowContext(ctx, "SELECT "+assetColumns+" FROM assets WHERE space_id=? AND sha256=?", id, digest))
	if e == nil {
		return existing, nil
	}
	if !errors.Is(e, ErrNotFound) {
		return Asset{}, e
	}
	a := Asset{ID: uuid.NewString(), SpaceID: id, Name: name, MIME: kind, Bytes: n, SHA256: digest, Status: "ready", CreatedAt: now()}
	if strings.HasPrefix(kind, "video/") || (strings.HasPrefix(kind, "image/") && kind != "image/svg+xml") {
		a.Status = "processing"
	}
	dir := filepath.Dir(s.assetFile(id, a.ID, "original"))
	if e = os.MkdirAll(dir, 0700); e != nil {
		return Asset{}, e
	}
	if e = os.Rename(tmp, filepath.Join(dir, "original")); e != nil {
		os.RemoveAll(dir)
		return Asset{}, e
	}
	_, e = s.db.ExecContext(ctx, "INSERT INTO assets("+assetColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)", a.ID, id, name, kind, n, digest, 0, 0, 0, a.Status, "", false, false, a.CreatedAt)
	if e != nil {
		os.RemoveAll(dir)
		if other, err := scanAsset(s.db.QueryRowContext(ctx, "SELECT "+assetColumns+" FROM assets WHERE space_id=? AND sha256=?", id, digest)); err == nil {
			return other, nil
		}
		return Asset{}, e
	}
	s.wakeMedia()
	return a, nil
}
func (s *Store) wakeMedia() {
	select {
	case s.mediaWake <- struct{}{}:
	default:
	}
}
func (s *Store) RetryAsset(ctx context.Context, spaceID, id string) (Asset, error) {
	a, e := s.Asset(ctx, spaceID, id)
	if e != nil {
		return a, e
	}
	if a.Status != "failed" {
		return a, nil
	}
	_, e = s.db.ExecContext(ctx, "UPDATE assets SET status='processing',error='' WHERE space_id=? AND id=?", spaceID, id)
	if e != nil {
		return a, e
	}
	s.wakeMedia()
	return s.Asset(ctx, spaceID, id)
}
func (s *Store) startMediaWorker() {
	ctx, cancel := context.WithCancel(context.Background())
	s.mediaCancel = cancel
	s.mediaWG.Add(1)
	// Remove only abandoned partial uploads. Never prune registered originals.
	_ = os.RemoveAll(filepath.Join(s.assetRoot, ".uploads"))
	go func() {
		defer s.mediaWG.Done()
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			case <-s.mediaWake:
			}
			for ctx.Err() == nil {
				a, e := scanAsset(s.db.QueryRowContext(ctx, "SELECT "+assetColumns+" FROM assets WHERE status='processing' ORDER BY created_at LIMIT 1"))
				if e != nil {
					break
				}
				e = s.processAsset(ctx, &a)
				if ctx.Err() != nil {
					return
				}
				a.Status = "ready"
				a.Error = ""
				if e != nil {
					a.Status = "failed"
					a.Error = e.Error()
					if len(a.Error) > 300 {
						a.Error = a.Error[:300]
					}
				}
				_, _ = s.db.ExecContext(ctx, "UPDATE assets SET width=?,height=?,duration_ms=?,status=?,error=?,has_thumbnail=?,has_playback=? WHERE space_id=? AND id=?", a.Width, a.Height, a.DurationMS, a.Status, a.Error, a.HasThumbnail, a.HasPlayback, a.SpaceID, a.ID)
			}
		}
	}()
	s.wakeMedia()
}
func (s *Store) processAsset(parent context.Context, a *Asset) error {
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()
	source := s.assetFile(a.SpaceID, a.ID, "original")
	if strings.HasPrefix(a.MIME, "image/") {
		f, e := os.Open(source)
		if e != nil {
			return e
		}
		config, _, e := image.DecodeConfig(f)
		if e != nil {
			f.Close()
			return errors.New("Image format is not supported")
		}
		if int64(config.Width)*int64(config.Height) > 64_000_000 {
			f.Close()
			return errors.New("Image dimensions are too large")
		}
		f.Close()
		encoded, e := os.ReadFile(source)
		if e != nil {
			return e
		}
		img, _, e := image.Decode(bytes.NewReader(encoded))
		if e != nil {
			return e
		}
		img = attachments.ApplyImageOrientation(img, encoded, a.MIME)
		a.Width = img.Bounds().Dx()
		a.Height = img.Bounds().Dy()
		w, h := a.Width, a.Height
		if w > 640 || h > 640 {
			if w >= h {
				h = max(1, h*640/w)
				w = 640
			} else {
				w = max(1, w*640/h)
				h = 640
			}
		}
		thumb := image.NewRGBA(image.Rect(0, 0, w, h))
		stddraw.Draw(thumb, thumb.Bounds(), image.NewUniform(color.White), image.Point{}, stddraw.Src)
		xdraw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), img, img.Bounds(), stddraw.Over, nil)
		dest := s.assetFile(a.SpaceID, a.ID, "thumbnail")
		f, e = os.Create(dest + ".part")
		if e != nil {
			return e
		}
		e = jpeg.Encode(f, thumb, &jpeg.Options{Quality: 80})
		e = errors.Join(e, f.Close())
		if e != nil {
			os.Remove(dest + ".part")
			return e
		}
		if e = os.Rename(dest+".part", dest); e != nil {
			return e
		}
		a.HasThumbnail = true
		return nil
	}
	return s.processVideo(ctx, a, source)
}
func mediaCommand(ctx context.Context, name string, args ...string) error {
	command := exec.CommandContext(ctx, name, args...)
	message, e := command.CombinedOutput()
	if e != nil {
		return fmt.Errorf("Media processing failed (%s): %s", name, strings.TrimSpace(string(message)))
	}
	return nil
}
