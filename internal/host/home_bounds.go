package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"kami/internal/executor"
)

// Agents work in the homes, and people in channels in the restricted one. What lies
// there may have been planted for the Host, which runs as root, to run or to follow.
// So the Host runs a program that uses a home only within the bounds of that home's
// own agents, and reaches its files only through a folder that no link leads out of.

// homeWork is a place for programs that work on a home.
type homeWork struct {
	home        *hostHome
	access      executor.Access
	folder      string // temporary, and the program's own
	environment []string
}

// work prepares the bounds: the home can be changed, and neither the Host's data nor
// the other home can.
func (h *hostHome) work(environment []string) (*homeWork, error) {
	folder, err := os.MkdirTemp("", "kami-home-")
	if err != nil {
		return nil, err
	}
	return &homeWork{home: h, folder: folder, environment: append(toolEnvironment(environment), "TMPDIR="+folder), access: executor.Access{
		Own: []string{folder}, Write: []string{h.directory}, Read: []string{h.image},
		Hidden: []string{filepath.Join(filepath.Dir(h.directory), ".dsh")}, Owner: !h.shared,
	}}, nil
}

func (w *homeWork) close() { _ = os.RemoveAll(w.folder) }

// run returns what the program printed. Whatever it started in its group ends with it.
func (w *homeWork) run(ctx context.Context, name string, arguments ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	program, err := boundProgram(w.access, w.environment, name, arguments...)
	if err != nil {
		return "", err
	}
	var output, failure cappedOutput
	program.Dir = "/"
	program.Stdout, program.Stderr = &output, &failure
	program.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	program.WaitDelay = 5 * time.Second
	if err := program.Start(); err != nil {
		return "", err
	}
	finished := make(chan struct{})
	signal := func(signal syscall.Signal) { _ = syscall.Kill(-program.Process.Pid, signal) }
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-finished:
			return
		case <-ctx.Done():
			signal(syscall.SIGTERM)
		}
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			signal(syscall.SIGKILL)
		}
	}()
	err = program.Wait()
	close(finished)
	<-stopped
	signal(syscall.SIGKILL)
	if ctx.Err() != nil {
		return output.String(), ctx.Err()
	}
	if err != nil {
		return output.String(), fmt.Errorf("%s: %w: %s", filepath.Base(name), err, lastLines(output.String()+failure.String(), 4))
	}
	return output.String(), nil
}

// cappedOutput keeps the start of what a program prints, which may never end.
type cappedOutput struct{ bytes.Buffer }

func (o *cappedOutput) Write(data []byte) (int, error) {
	_, _ = o.Buffer.Write(data[:min(len(data), 4<<20-o.Len())])
	return len(data), nil
}

// within calls do with the home as a root and the name that path has in it.
func (h *hostHome) within(path string, do func(root *os.Root, name string) error) error {
	name, err := filepath.Rel(h.directory, path)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(h.directory)
	if err != nil {
		return err
	}
	defer root.Close()
	return do(root, name)
}

// read returns a small file of the home. A pipe or a device in its place would
// otherwise hold up the Host for ever.
func (h *hostHome) read(path string) (data []byte, err error) {
	err = h.within(path, func(root *os.Root, name string) error {
		file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return fmt.Errorf("%s is not a file that Kami wrote", path)
		}
		data, err = io.ReadAll(io.LimitReader(file, 1<<20))
		return err
	})
	return data, err
}

func (h *hostHome) exists(path string) bool {
	return h.within(path, func(root *os.Root, name string) error { _, err := root.Lstat(name); return err }) == nil
}

// write replaces a file of the home at once and for good. In the restricted home it
// belongs to the user that works there.
func (h *hostHome) write(path, content string, mode fs.FileMode) error {
	return h.within(path, func(root *os.Root, name string) error {
		temporary := filepath.Join(filepath.Dir(name), ".kami-"+rand.Text())
		file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if h.shared && os.Geteuid() == 0 {
			err = file.Chown(executor.SharedUser, executor.SharedUser)
		}
		if err == nil {
			_, err = file.WriteString(content)
		}
		if err = errors.Join(err, file.Chmod(mode), file.Sync(), file.Close()); err == nil {
			err = root.Rename(temporary, name)
		}
		if err != nil {
			_ = root.Remove(temporary)
			return err
		}
		folder, err := root.Open(filepath.Dir(name))
		if err != nil {
			return err
		}
		return errors.Join(folder.Sync(), folder.Close())
	})
}

func (h *hostHome) remove(path string) error {
	return h.within(path, func(root *os.Root, name string) error { return root.Remove(name) })
}
