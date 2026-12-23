package assets

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func bundle(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range names {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte("published asset content"))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBundleDownloadedOnceForConcurrentAssetsAndRedownloadedAfterCacheRemoval(t *testing.T) {
	data := bundle(t, "app/cover.png", "app/mobile.png")
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write(data)
	}))
	defer upstream.Close()
	c := &Cache{Root: filepath.Join(t.TempDir(), "assets")}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			name := []string{"app/cover.png", "app/mobile.png"}[i%2]
			f, err := c.Open(t.Context(), upstream.Client(), upstream.URL, name)
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			b, err := io.ReadAll(f)
			if err != nil || string(b) != "published asset content" {
				t.Error(string(b), err)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("concurrent assets downloaded the archive repeatedly", calls.Load())
	}
	if err := os.RemoveAll(c.Root); err != nil {
		t.Fatal(err)
	}
	f, err := c.Open(t.Context(), upstream.Client(), upstream.URL, "app/cover.png")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if calls.Load() != 2 {
		t.Fatal("deleted cache was not rebuilt")
	}
}

func TestInvalidBundleIsNotCachedAndMayBeRetried(t *testing.T) {
	for _, invalid := range [][]byte{[]byte("not a zip"), bundle(t, "../escape.png"), bundle(t, "/absolute.png"), bundle(t, `app\escape.png`), bundle(t, "app/cover.png", "app/cover.png")} {
		var calls atomic.Int32
		good := bundle(t, "app/cover.png")
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				_, _ = w.Write(invalid)
			} else {
				_, _ = w.Write(good)
			}
		}))
		c := &Cache{Root: t.TempDir()}
		if _, err := c.Open(t.Context(), upstream.Client(), upstream.URL, "app/cover.png"); err == nil {
			t.Fatal("accepted invalid archive")
		}
		files, _ := os.ReadDir(c.Root)
		if len(files) != 0 {
			t.Fatal("partial download/extraction left behind", files)
		}
		f, err := c.Open(t.Context(), upstream.Client(), upstream.URL, "app/cover.png")
		if err != nil {
			t.Fatal("failed bundle was not retried", err)
		}
		f.Close()
		upstream.Close()
	}
}

func TestArchiveSymlinksAndOversizedEntriesAreRejected(t *testing.T) {
	for _, symlink := range []bool{true, false} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		h := &zip.FileHeader{Name: "app/cover.png"}
		if symlink {
			h.SetMode(os.ModeSymlink | 0777)
		} else {
			h.UncompressedSize64 = maxExtracted + 1
		}
		f, _ := z.CreateRaw(h)
		_, _ = f.Write([]byte("bad"))
		_ = z.Close()
		archive := filepath.Join(t.TempDir(), "assets.zip")
		_ = os.WriteFile(archive, b.Bytes(), 0600)
		if err := extract(t.Context(), archive, filepath.Join(t.TempDir(), "files")); err == nil {
			t.Fatal("accepted symlink/oversized entry", symlink)
		}
	}
}

func TestCachedAssetsSupportRangesHEADAndETagAndRetainOnlyCurrentBundles(t *testing.T) {
	data := bundle(t, "app/setup.mp4")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) }))
	defer upstream.Close()
	c := &Cache{Root: t.TempDir()}
	serve := func(method string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/assets/app/setup.mp4", nil)
		for key, value := range headers {
			r.Header.Set(key, value)
		}
		w := httptest.NewRecorder()
		if err := c.Serve(w, r, upstream.Client(), upstream.URL, "app/setup.mp4"); err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := serve("GET", map[string]string{"Range": "bytes=0-8"})
	if w.Code != 206 || w.Body.String() != "published" || w.Header().Get("Content-Type") != "video/mp4" {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	w = serve("HEAD", nil)
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "23" {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	w = serve("GET", map[string]string{"If-None-Match": w.Header().Get("ETag")})
	if w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal(w.Code, w.Body)
	}
	c.Retain([]string{upstream.URL})
	if _, err := os.Stat(filepath.Join(c.Root, key(upstream.URL))); err != nil {
		t.Fatal(err)
	}
	c.Retain([]string{"https://example.com/new/assets.zip"})
	if _, err := os.Stat(filepath.Join(c.Root, key(upstream.URL))); !os.IsNotExist(err) {
		t.Fatal("obsolete archive remains", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Open(ctx, upstream.Client(), upstream.URL, "app/setup.mp4"); err == nil {
		t.Fatal("canceled request downloaded assets")
	}
	if !strings.HasSuffix(New("plugins").Root, filepath.Join("kami", "assets", "plugins")) {
		t.Fatal("cache is not in the temporary assets directory")
	}
}
