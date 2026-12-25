package cliagents

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"kami/harness/permission"
	"kami/internal/cliagents/driver"
	"kami/internal/executor"
)

// staging is where one CLI is installed before it gets its place. Only new becomes
// part of the installation.
type staging struct{ new, work, old string }

// latest is the version that a vendor offers.
type latest struct{ Version, URL, SHA512 string }

const npmRegistry = "https://registry.npmjs.org/"

// numbered keeps a version from being called "current", or anything else that is not
// a version.
var numbered = regexp.MustCompile(`^[0-9]`)

// latest asks the vendor. A version whose program is not published yet is an error:
// for Codex that takes some minutes.
func (i *Installs) latest(ctx context.Context, spec Spec) (latest, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var found latest
	var err error
	switch {
	case spec.Manifest != "":
		err = i.getJSON(ctx, strings.ReplaceAll(spec.Manifest, "{arch}", runtime.GOARCH), &found)
	case spec.Latest != "":
		var answer struct {
			Distribution, Version string
			Metadata              struct{ Package string }
		}
		err = i.getJSON(ctx, spec.Latest, &answer)
		if err == nil && (answer.Distribution != "npm" || answer.Metadata.Package != spec.Package) {
			// The program would not be where Kami looks for it.
			err = fmt.Errorf("it now comes as %q from %q, which this version of Kami does not know", answer.Metadata.Package, answer.Distribution)
		}
		found.Version = answer.Version
	default:
		err = i.getJSON(ctx, npmRegistry+spec.Package+"/latest", &found)
	}
	if err == nil && (!versionName.MatchString(found.Version) || !numbered.MatchString(found.Version)) {
		err = fmt.Errorf("%q is not a version", found.Version)
	}
	if err != nil || spec.Manifest != "" {
		return found, err
	}
	part, ok := spec.parts[runtime.GOARCH]
	if !ok {
		return found, fmt.Errorf("it does not run on this kind of computer (%s)", runtime.GOARCH)
	}
	var published struct {
		Dist struct{ Tarball, Integrity string }
	}
	if err := i.getJSON(ctx, npmRegistry+strings.ReplaceAll(part, "{version}", found.Version), &published); err != nil {
		return found, err
	}
	// npm writes sums in base64 and can list several.
	for sum := range strings.FieldsSeq(published.Dist.Integrity) {
		if encoded, isSHA512 := strings.CutPrefix(sum, "sha512-"); isSHA512 {
			decoded, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return found, fmt.Errorf("read the sha512 of %s: %w", part, err)
			}
			found.URL, found.SHA512 = published.Dist.Tarball, hex.EncodeToString(decoded)
			return found, nil
		}
	}
	return found, fmt.Errorf("%s has no sha512", part)
}

func (i *Installs) getJSON(ctx context.Context, address string, out any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	response, err := i.Client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", address, response.Status)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s: %w", address, err)
	}
	return nil
}

// download gets an archive, compares it with the vendor's sha512 and unpacks it.
func (i *Installs) download(ctx context.Context, latest latest, s staging) error {
	if address, err := url.Parse(latest.URL); err != nil || address.Scheme != "https" {
		return passing{fmt.Errorf("the vendor names no safe address: %q", latest.URL)}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(i.timing.stall, func() { cancel(errors.New("the download stopped arriving")) })
	defer stalled.Stop()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, latest.URL, nil)
	if err != nil {
		return passing{err}
	}
	response, err := i.Client.Do(request)
	if err != nil {
		return passing{cmpCause(ctx, err)}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return passing{fmt.Errorf("%s answered %s", latest.URL, response.Status)}
	}
	archive, err := os.Create(filepath.Join(s.work, "download"))
	if err != nil {
		return passing{err}
	}
	defer archive.Close()
	sum := sha512.New()
	const most = 2 << 30
	size, err := io.Copy(io.MultiWriter(archive, sum), io.LimitReader(&moving{response.Body, stalled, i.timing.stall}, most))
	if err != nil {
		return passing{fmt.Errorf("the download broke off after %d bytes: %w", size, cmpCause(ctx, err))}
	}
	if got := hex.EncodeToString(sum.Sum(nil)); !strings.EqualFold(got, latest.SHA512) {
		return passing{fmt.Errorf("the download does not have the vendor's sha512: it has %s and should have %s", got, latest.SHA512)}
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return passing{err}
	}
	return passed(unpack(archive, s.new))
}

// moving puts off the end of a download for as long as something arrives.
type moving struct {
	io.Reader
	stalled *time.Timer
	limit   time.Duration
}

func (m *moving) Read(buffer []byte) (int, error) {
	n, err := m.Reader.Read(buffer)
	if n > 0 {
		m.stalled.Reset(m.limit)
	}
	return n, err
}

func cmpCause(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

// unpack writes the files and folders of a .tar.gz. Links are refused, because none of
// the archives has any.
func unpack(archive io.Reader, folder string) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	uncompressed, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	const most = 4 << 30
	files := tar.NewReader(io.LimitReader(uncompressed, most))
	for {
		header, err := files.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(header.Name)
		switch header.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeReg:
			err = root.MkdirAll(filepath.Dir(name), 0o755)
			var file *os.File
			if err == nil {
				file, err = root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644|header.FileInfo().Mode().Perm()&0o111)
			}
			if err == nil {
				_, err = io.Copy(file, files)
				err = errors.Join(err, file.Close())
			}
		case tar.TypeXGlobalHeader:
		default:
			err = errors.New("neither a file nor a folder")
		}
		if err != nil {
			return fmt.Errorf("unpack %s: %w", header.Name, err)
		}
	}
}

// bounded is the environment of a program that belongs to no account. It may read the
// system and folder, and write only in work. The rest of the data folder is closed to
// it, with the sign-ins and both homes. owner says with which rights it runs.
func (i *Installs) bounded(program, work, folder string, owner bool) driver.Environment {
	session := rand.Text()
	variables := variableList{}
	for _, name := range inherited {
		if value, found := os.LookupEnv(name); found {
			variables.set(name + "=" + value)
		}
	}
	// Not the PATH of a home, in which anybody may have put a program.
	variables.set("PATH=/usr/local/bin:/usr/bin:/bin", "HOME="+work, "TMPDIR="+work, "SHELL=/bin/bash", driver.SessionVariable+"="+session)
	return driver.Environment{
		Binary: program, Variables: variables, Private: work, Files: work, Programs: i.Programs,
		Access: executor.Access{Own: []string{work}, Read: []string{folder}, Hidden: []string{i.Folders.Root}, Owner: owner, Groups: groupsOf(session)},
	}
}

// try starts a new version as it will be started later: with the owner's user, and
// with the one for channels if it can work for them. It has no account, so it is
// signed out. This is the first time that something from the internet runs.
func (i *Installs) try(ctx context.Context, spec Spec, s staging) error {
	program, err := spec.Program(s.new, runtime.GOARCH)
	if err != nil {
		return err
	}
	for _, owner := range []bool{true, false} {
		if !owner && spec.Terminals {
			continue
		}
		work, err := os.MkdirTemp(s.work, "try-")
		if err != nil {
			return passing{err}
		}
		env := i.bounded(program, work, s.new, owner)
		variables := variableList(env.Variables)
		variables.set(spec.Variables...)
		if spec.Private != "" {
			variables.set(spec.Private + "=" + work)
		}
		if spec.ID == OpenCode {
			variables.set("OPENCODE_SERVER_PASSWORD=" + rand.Text())
		}
		env.Variables = variables
		err = i.step(ctx, env, "--version", func(ctx context.Context) error {
			_, err := runToEnd(ctx, env, work, "--version")
			return err
		})
		if err == nil {
			env.Arguments = spec.Arguments
			err = i.step(ctx, env, "the opening handshake", func(ctx context.Context) error { return i.checks[spec.ID](ctx, env) })
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (i *Installs) step(ctx context.Context, env driver.Environment, name string, run func(context.Context) error) error {
	limited, cancel := context.WithTimeout(ctx, i.timing.check)
	defer cancel()
	err := run(limited)
	if err == nil {
		return nil
	}
	err = fmt.Errorf("%s failed: %w", name, err)
	if errors.As(err, new(permission.Failure)) {
		// It did not start. If nothing starts here, the version is not the reason.
		env.Binary, env.Arguments = "/bin/sh", nil
		if _, other := runToEnd(ctx, env, env.Files, "-c", "true"); other != nil {
			return passing{err}
		}
	}
	var exit driver.Exit
	ended := errors.As(err, &exit) && (exit.Signal == syscall.SIGKILL.String() || exit.Signal == syscall.SIGTERM.String())
	if limited.Err() != nil || ended {
		return doubt{err}
	}
	return err
}

// runToEnd runs a program and returns the last of what it printed. Nothing that it
// started goes on afterwards.
func runToEnd(ctx context.Context, env driver.Environment, folder string, arguments ...string) (string, error) {
	p, err := driver.Start(env, folder, arguments...)
	if err != nil {
		return "", err
	}
	_ = p.CloseInput()
	stop := context.AfterFunc(ctx, func() { _ = p.Stop(nil) })
	defer stop()
	var lines []string
	for {
		line, err := p.ReadLine()
		if len(line) > 0 {
			lines = append(lines[max(0, len(lines)-40):], shortLine(line))
		}
		if err != nil {
			break
		}
	}
	left := p.Stop(nil)
	exit := p.Exit()
	output := strings.Join(lines, "\n")
	if exit.Code != 0 {
		return output, errors.Join(exit, left)
	}
	return output, left
}

func shortLine(line []byte) string { return string(line[:min(len(line), 1000)]) }

// seal makes a finished installation the Host's, readable for everybody and writable
// for nobody else, and puts it on the disk for good.
func seal(folder string) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if os.Geteuid() == 0 {
			if err := root.Lchown(name, 0, 0); err != nil {
				return err
			}
		}
		mode := fs.FileMode(0o755)
		switch entry.Type() {
		case fs.ModeSymlink:
			return nil
		case fs.ModeDir:
		case 0:
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if info.Mode()&0o111 == 0 {
				mode = 0o644
			}
		default:
			return fmt.Errorf("%s is neither a file nor a folder", name)
		}
		if err := root.Chmod(name, mode); err != nil {
			return err
		}
		file, err := root.Open(name)
		if err != nil {
			return err
		}
		return errors.Join(file.Sync(), file.Close())
	})
}
