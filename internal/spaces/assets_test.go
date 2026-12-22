package spaces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testPhoto(t *testing.T, fill color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 80, 60))
	for y := 0; y < 60; y++ {
		for x := 0; x < 80; x++ {
			img.Set(x, y, fill)
		}
	}
	var out bytes.Buffer
	if e := png.Encode(&out, img); e != nil {
		t.Fatal(e)
	}
	return out.Bytes()
}
func assetReady(t *testing.T, s *Store, id, key string) Asset {
	t.Helper()
	end := time.Now().Add(20 * time.Second)
	for time.Now().Before(end) {
		a, e := s.Asset(t.Context(), id, key)
		if e != nil {
			t.Fatal(e)
		}
		if a.Status != "processing" {
			if a.Status == "failed" {
				t.Fatal(a.Error)
			}
			return a
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("media processing timeout")
	return Asset{}
}
func TestSpaceAssetUploadAndRange(t *testing.T) {
	s, _ := testStore(t)
	v, _ := s.Create(t.Context(), "Files", "other")
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, _ := form.CreateFormFile("file", "report.txt")
	io.WriteString(file, "0123456789")
	form.Close()
	request := httptest.NewRequest("POST", "/v1/spaces/"+v.ID+"/assets", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	reply := httptest.NewRecorder()
	s.Handler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal(reply.Body)
	}
	var a Asset
	if json.Unmarshal(reply.Body.Bytes(), &a) != nil || a.Bytes != 10 {
		t.Fatal(reply.Body)
	}
	for _, method := range []string{"GET", "HEAD"} {
		request = httptest.NewRequest(method, "/v1/spaces/"+v.ID+"/assets/"+a.ID+"/content", nil)
		request.Header.Set("Range", "bytes=2-4")
		reply = httptest.NewRecorder()
		s.Handler().ServeHTTP(reply, request)
		if reply.Code != 206 || reply.Header().Get("Content-Range") != "bytes 2-4/10" || reply.Header().Get("ETag") == "" {
			t.Fatalf("%s range: %d %s", method, reply.Code, reply.Body)
		}
		if method == "GET" && reply.Body.String() != "234" {
			t.Fatal(reply.Body)
		}
	}
	again, e := s.ImportAsset(t.Context(), v.ID, "renamed.txt", strings.NewReader("0123456789"))
	if e != nil || again.ID != a.ID {
		t.Fatal("duplicate file stored twice")
	}
	foreign, _ := s.Create(t.Context(), "Other", "other")
	if _, e = s.Asset(t.Context(), foreign.ID, a.ID); e == nil {
		t.Fatal("asset resolved in wrong Space")
	}
}
func createTestVideo(t *testing.T, path string) {
	t.Helper()
	if _, e := exec.LookPath("ffmpeg"); e != nil {
		t.Skip("ffmpeg not installed")
	}
	cmd := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-y", "-f", "lavfi", "-i", "color=c=blue:s=160x120:r=15:d=1", "-c:v", "libx264", "-pix_fmt", "yuv420p", path)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("video fixture: %v %s", e, out)
	}
}
func TestSpaceVideoProcessingAndOriginal(t *testing.T) {
	s, _ := testStore(t)
	v, _ := s.Create(t.Context(), "Video", "other")
	path := filepath.Join(t.TempDir(), "clip.mp4")
	createTestVideo(t, path)
	f, _ := os.Open(path)
	a, e := s.ImportAsset(t.Context(), v.ID, "clip.mp4", f)
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	ready := assetReady(t, s, v.ID, a.ID)
	if !ready.HasPlayback || !ready.HasThumbnail || ready.DurationMS <= 0 {
		t.Fatalf("incomplete video: %+v", ready)
	}
	if _, e = os.Stat(s.assetFile(v.ID, a.ID, "original")); e != nil {
		t.Fatal("processing removed original")
	}
}

func TestCompatibleFastStartVideoUsesOriginal(t *testing.T) {
	s, _ := testStore(t)
	v, err := s.Create(t.Context(), "Video", "other")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	input, output := filepath.Join(dir, "input.mp4"), filepath.Join(dir, "fast.mp4")
	createTestVideo(t, input)
	if raw, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-i", input, "-c", "copy", "-movflags", "+faststart", output).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	f, err := os.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.ImportAsset(t.Context(), v.ID, "fast.mp4", f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	ready := assetReady(t, s, v.ID, a.ID)
	if ready.HasPlayback || !ready.HasThumbnail {
		t.Fatalf("compatible video should use original: %+v", ready)
	}
	r := httptest.NewRecorder()
	s.Handler().ServeHTTP(r, httptest.NewRequest("GET", "/v1/spaces/"+v.ID+"/assets/"+a.ID+"/content?variant=playback", nil))
	if r.Code != 200 || int64(r.Body.Len()) != a.Bytes {
		t.Fatalf("original playback: %d", r.Code)
	}
}

func TestSpaceMediaBrowser(t *testing.T) {
	if os.Getenv("RUN_SPACES_BROWSER") != "1" {
		t.Skip("opt-in real browser and Electron media flow")
	}
	s, v, root := seedMediaDemo(t)
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	script, _ := filepath.Abs("../../desktop/scripts/space-media-smoke.cjs")
	command := exec.CommandContext(t.Context(), "node", script)
	command.Dir = filepath.Dir(filepath.Dir(script))
	command.Env = append(os.Environ(), "SPACES_BACKEND="+server.URL, "SPACES_ID="+v.ID, "SPACES_UPLOAD="+filepath.Join(root, "upload.png"), "SPACES_VIDEO="+filepath.Join(root, "assets", "clip.mp4"))
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if e := command.Run(); e != nil {
		t.Fatal(e)
	}
}

func seedMediaDemo(t *testing.T) (*Store, Space, string) {
	t.Helper()
	s, e := Open(filepath.Join(t.TempDir(), "spaces.sqlite"), filepath.Join(filepath.Dir(filepath.Join(t.TempDir(), "spaces.sqlite")), "projects"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	v, _ := s.Create(t.Context(), "Media gallery", "other")
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "assets"), 0700)
	os.WriteFile(filepath.Join(root, "assets", "cover.png"), testPhoto(t, color.RGBA{B: 210, A: 255}), 0600)
	os.WriteFile(filepath.Join(root, "upload.png"), testPhoto(t, color.RGBA{R: 210, A: 255}), 0600)
	createTestVideo(t, filepath.Join(root, "assets", "clip.mp4"))
	if e := os.WriteFile(filepath.Join(root, "assets", "notice.txt"), []byte("School trip on Friday"), 0600); e != nil {
		t.Fatal(e)
	}
	code, e := os.ReadFile("testdata/media.tsx")
	if e != nil {
		t.Fatal(e)
	}
	os.WriteFile(filepath.Join(root, "App.tsx"), code, 0600)
	if _, e = publishTestProject(t, s, t.Context(), v.ID, root, "App.tsx", `.media-background{background-image:url("./assets/cover.png");height:32px}`); e != nil {
		t.Fatal(e)
	}
	assets, _ := s.Assets(t.Context(), v.ID, 0)
	for _, a := range assets.Assets {
		assetReady(t, s, v.ID, a.ID)
	}

	return s, v, root
}

func TestLargeSpaceUploadThroughDesktopGateway(t *testing.T) {
	if os.Getenv("RUN_SPACE_LARGE_UPLOAD") != "1" {
		t.Skip("opt-in 100 MiB streaming upload")
	}
	s, _ := testStore(t)
	v, err := s.Create(t.Context(), "Large files", "other")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	script, _ := filepath.Abs("../../desktop/scripts/space-upload-stream.cjs")
	command := exec.CommandContext(t.Context(), "node", script)
	command.Env = append(os.Environ(), "SPACES_BACKEND="+server.URL, "SPACES_ID="+v.ID)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	} else {
		t.Log(string(output))
	}
	page, err := s.Assets(t.Context(), v.ID, 0)
	if err != nil || len(page.Assets) != 1 || page.TotalBytes != 100<<20 {
		t.Fatalf("large upload result: %+v %v", page, err)
	}
}

func TestInterruptedUploadLeavesNoPartialResource(t *testing.T) {
	s, _ := testStore(t)
	v, err := s.Create(t.Context(), "Cancel", "other")
	if err != nil {
		t.Fatal(err)
	}
	r, w := io.Pipe()
	go func() { _, _ = w.Write([]byte("partial upload")); _ = w.CloseWithError(io.ErrUnexpectedEOF) }()
	if _, err = s.ImportAsset(t.Context(), v.ID, "file.bin", r); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	r.Close()
	page, err := s.Assets(t.Context(), v.ID, 0)
	if err != nil || len(page.Assets) != 0 {
		t.Fatalf("partial resource registered: %+v %v", page, err)
	}
	parts, err := os.ReadDir(filepath.Join(s.assetRoot, ".uploads"))
	if err != nil || len(parts) != 0 {
		t.Fatalf("partial upload not cleaned: %v %v", parts, err)
	}
}

func TestFailedProcessingRetrySurvivesStoreRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spaces.sqlite")
	s, err := Open(path, filepath.Join(filepath.Dir(path), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Create(t.Context(), "Retry", "other")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.ImportAsset(t.Context(), v.ID, "broken.mp4", strings.NewReader("broken video"))
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().Add(20 * time.Second)
	for time.Now().Before(end) {
		a, err = s.Asset(t.Context(), v.ID, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if a.Status == "failed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if a.Status != "failed" || a.Error == "" {
		t.Fatalf("no processing feedback: %+v", a)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, filepath.Join(filepath.Dir(path), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	retry, err := s.RetryAsset(t.Context(), v.ID, a.ID)
	if err != nil || retry.ID != a.ID {
		t.Fatalf("retry replaced original: %+v %v", retry, err)
	}
	// A corrupt file can still be downloaded; retry does not require reupload.
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, httptest.NewRequest("GET", "/v1/spaces/"+v.ID+"/assets/"+a.ID+"/content", nil))
	if response.Code != 200 || response.Body.String() != "broken video" {
		t.Fatal(response.Code)
	}
	page, err := s.Assets(context.Background(), v.ID, 0)
	if err != nil || len(page.Assets) != 1 {
		t.Fatal("retry duplicated asset", err)
	}
}

func TestPendingThumbnailResumesAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spaces.sqlite")
	s, err := Open(path, filepath.Join(filepath.Dir(path), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	s.mediaCancel()
	s.mediaWG.Wait()
	v, err := s.Create(t.Context(), "Pending", "other")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.ImportAsset(t.Context(), v.ID, "photo.png", bytes.NewReader(testPhoto(t, color.RGBA{G: 210, A: 255})))
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != "processing" {
		t.Fatal(a)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, filepath.Join(filepath.Dir(path), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ready := assetReady(t, s, v.ID, a.ID)
	if !ready.HasThumbnail {
		t.Fatal("pending media was not resumed")
	}
}

func TestNonMP4VideoIsConvertedForPlayback(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	path := filepath.Join(t.TempDir(), "clip.webm")
	cmd := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=c=green:s=160x120:r=15:d=1", "-c:v", "libvpx-vp9", path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	s, _ := testStore(t)
	v, err := s.Create(t.Context(), "Convert", "other")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.ImportAsset(t.Context(), v.ID, "clip.webm", file)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	ready := assetReady(t, s, v.ID, a.ID)
	if !ready.HasPlayback || !ready.HasThumbnail || !videoFastStart(s.assetFile(v.ID, a.ID, "playback")) {
		t.Fatalf("incompatible playback not converted: %+v", ready)
	}
}

func TestUploadedDocumentsCannotRunInTheControllerOrigin(t *testing.T) {
	s, _ := testStore(t)
	v, err := s.Create(t.Context(), "Uploads", "other")
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"page.html": "<html><script>1</script></html>", "drawing.svg": `<svg xmlns="http://www.w3.org/2000/svg"><script>1</script></svg>`, "notes.txt": "plain"} {
		a, err := s.ImportAsset(t.Context(), v.ID, name, strings.NewReader(content))
		if err != nil {
			t.Fatal(name, err)
		}
		recorder := httptest.NewRecorder()
		s.Handler().ServeHTTP(recorder, httptest.NewRequest("GET", "/v1/spaces/"+v.ID+"/assets/"+a.ID+"/content", nil))
		policy := recorder.Header().Get("Content-Security-Policy")
		if recorder.Code != 200 || strings.HasPrefix(policy, "sandbox;") != (name != "notes.txt") {
			t.Fatalf("%s: %d %q %s", name, recorder.Code, policy, a.MIME)
		}
	}
}
