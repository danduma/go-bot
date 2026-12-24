package integration

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func saveAppFiles(t *testing.T, manager *fixtureManager, ctx context.Context, output string) {
	t.Helper()
	raw := manager.Exec(t, ctx, "sh", "-c", "if test -d /root/harness/.dsh/apps/apps; then tar -cf - -C /root/harness/.dsh/apps/apps .; fi")
	if len(raw) == 0 {
		return
	}
	root := filepath.Join(output, "host-apps")
	os.RemoveAll(root)
	os.MkdirAll(root, 0700)
	reader := tar.NewReader(bytes.NewReader(raw))
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		name := strings.TrimPrefix(header.Name, "./")
		if name == "" {
			continue
		}
		name = strings.TrimSuffix(name, "/")
		if !fs.ValidPath(name) {
			t.Fatal("invalid snapshot path")
		}
		target := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(target), 0700)
		switch header.Typeflag {
		case tar.TypeDir:
			os.MkdirAll(target, 0700)
		case tar.TypeReg:
			file, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			_, err = io.Copy(file, reader)
			file.Close()
			if err != nil {
				t.Fatal(err)
			}
		case tar.TypeSymlink:
			if filepath.Base(header.Linkname) != header.Linkname {
				t.Fatal("invalid snapshot link")
			}
			if err = os.Symlink(header.Linkname, target); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("unsupported application snapshot entry")
		}
	}
}
