package apps

import (
	"encoding/binary"
	"image/color"
	"math"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAppBrowser(t *testing.T) {
	if os.Getenv("RUN_APPS_BROWSER") != "1" {
		t.Skip("opt-in actual Vite/Three.js/client checks")
	}
	environment := t.TempDir()
	root := filepath.Join(environment, "workspaces", "apps", "project")
	os.MkdirAll(root, 0700)
	template, err := os.OpenRoot("testdata/application")
	if err != nil {
		t.Fatal(err)
	}
	defer template.Close()
	if err = copyApplication(t.Context(), template, root); err != nil {
		t.Fatal(err)
	}
	modules, _ := filepath.Abs("../../build/apps/node_modules")
	if err = os.Symlink(modules, filepath.Join(environment, "workspaces", "apps", "node_modules")); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(root, "public", "geometry"), 0700)
	os.MkdirAll(filepath.Join(root, "public", "media"), 0700)
	os.WriteFile(filepath.Join(root, "public", "media", "cover.png"), testPhoto(t, color.RGBA{R: 230, G: 190, A: 255}), 0600)
	createTestVideo(t, filepath.Join(root, "public", "media", "clip.mp4"))
	positions := []float32{-1, 0, 0, 0, 1, 0, 0, 0, 0}
	raw := make([]byte, len(positions)*4)
	for i, x := range positions {
		binary.LittleEndian.PutUint32(raw[i*4:], math.Float32bits(x))
	}
	os.WriteFile(filepath.Join(root, "public", "geometry", "mesh.bin"), raw, 0600)
	os.WriteFile(filepath.Join(root, "public", "geometry", "scene.gltf"), []byte(`{"asset":{"version":"2.0"},"buffers":[{"uri":"mesh.bin","byteLength":36}],"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":36}],"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[-1,0,0],"max":[0,1,0]}],"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],"nodes":[{"mesh":0}],"scenes":[{"nodes":[0]}],"scene":0}`), 0600)
	command := exec.CommandContext(t.Context(), "node", filepath.Join(modules, "vite", "bin", "vite.js"), "build", "--base=./")
	command.Dir = root
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("ordinary Vite build: %v %s", err, out)
	}
	s, _ := testStore(t)
	v, err := s.Create(t.Context(), "Ordinary application", "game")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.PublishFiles(t.Context(), v.ID, root, "dist"); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	script, _ := filepath.Abs("../../desktop/scripts/app-smoke.cjs")
	if os.Getenv("APPS_NATIVE_MOBILE") == "1" {
		script, _ = filepath.Abs("../../mobile/scripts/app-android-smoke.cjs")
	}
	command = exec.CommandContext(t.Context(), "node", script)
	command.Env = append(os.Environ(), "APPS_BACKEND="+server.URL, "APPS_ID="+v.ID, "APPS_UPLOAD="+filepath.Join(root, "public", "media", "cover.png"))
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err = command.Run(); err != nil {
		t.Fatal(err)
	}
	uploads, err := s.Assets(t.Context(), v.ID, 0)
	expectedUploads := 1
	if os.Getenv("APPS_NATIVE_MOBILE") == "1" {
		expectedUploads = 0
	}
	if err != nil || len(uploads.Assets) != expectedUploads {
		t.Fatal("only SDK upload should create a resource record", uploads, err)
	}
}
