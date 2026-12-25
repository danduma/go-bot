package localstate

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOpenPrivateCorrectsTheMode(t *testing.T) {
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	path := filepath.Join(t.TempDir(), "settings.json")
	for _, mode := range []os.FileMode{0o600, 0o400, 0o644, 0o666, 0o777, 0o620} {
		log.Reset()
		if err := errors.Join(os.WriteFile(path, []byte("content"), 0o600), os.Chmod(path, mode)); err != nil {
			t.Fatal(err)
		}
		file, err := OpenPrivate(path)
		if err != nil {
			t.Fatalf("%o: %v", mode, err)
		}
		data, err := io.ReadAll(file)
		if err = errors.Join(err, file.Close()); err != nil || string(data) != "content" {
			t.Fatalf("%o: %q %v", mode, data, err)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%o stays %o (%v)", mode, info.Mode().Perm(), err)
		}
		if warned := strings.Contains(log.String(), path); warned != (mode&0o077 != 0) {
			t.Errorf("%o: warned %t: %s", mode, warned, log.String())
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpenPrivateRefusesWhatIsNotTheHostsFile(t *testing.T) {
	folder := t.TempDir()
	in := func(name string) string { return filepath.Join(folder, name) }
	if err := errors.Join(os.WriteFile(in("other"), []byte("other"), 0o644), os.Chmod(in("other"), 0o644), os.Symlink("other", in("link")), os.Symlink("missing", in("lost")),
		os.Mkdir(in("folder"), 0o755), unix.Mkfifo(in("pipe"), 0o644)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"link", "lost", "folder", "pipe"} {
		if file, err := OpenPrivate(in(name)); err == nil {
			_ = file.Close()
			t.Errorf("a %s was opened", name)
		} else if errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a %s counts as missing, so it would be replaced", name)
		}
	}
	if info, err := os.Stat(in("other")); err != nil || info.Mode().Perm() != 0o644 {
		t.Error("a file behind a link was changed", err)
	}
	if _, err := OpenPrivate(in("missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(in("other"), 12345, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPrivate(in("other")); err == nil {
			t.Error("another user's file was opened")
		}
	}
}
