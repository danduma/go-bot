package cliagents

import (
	"archive/tar"
	"compress/gzip"
	"context"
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
	"sync/atomic"
	"syscall"
	"time"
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

// The largest archive is 162 MB and the largest CLI 417 MB; see docs/agents.md.
const (
	mostArchive  = 1 << 30
	mostUnpacked = 2 << 30
)

// download gets an archive, compares it with the vendor's sha512 and unpacks it.
func (i *Installs) download(ctx context.Context, latest latest, s staging) error {
	if address, err := url.Parse(latest.URL); err != nil || address.Scheme != "https" {
		return passing{fmt.Errorf("the vendor names no safe address: %q", latest.URL)}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	arriving := &pace{minimum: i.timing.pace}
	go arriving.watch(ctx, i.timing.stall, cancel)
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
	sum, room := sha512.New(), &allowance{left: mostArchive, room: i.enoughRoomToWrite}
	arriving.Reader = response.Body
	size, err := io.Copy(io.MultiWriter(room, archive, sum), arriving)
	if err != nil {
		err = cmpCause(ctx, err)
	}
	cancel(nil) // The rest does not depend on the line.
	if errors.Is(err, errTooLarge) {
		return doubt{fmt.Errorf("the download is larger than %d MB", mostArchive>>20)}
	}
	if err != nil {
		return passing{fmt.Errorf("the download broke off after %d bytes: %w", size, err)}
	}
	if got := hex.EncodeToString(sum.Sum(nil)); !strings.EqualFold(got, latest.SHA512) {
		return doubt{fmt.Errorf("the download does not have the vendor's sha512: it has %s and should have %s", got, latest.SHA512)}
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return passing{err}
	}
	err = unpack(archive, s.new, &allowance{left: mostUnpacked, room: i.enoughRoomToWrite})
	if err == nil || errors.As(err, new(passing)) || errors.As(err, new(syscall.Errno)) {
		return passed(err) // The disk, or something else of this computer.
	}
	return doubt{fmt.Errorf("the archive is broken: %w", err)}
}

// pace ends a download that hardly moves. A slow line is allowed, but a server that
// sends a byte now and then would keep a CLI from ever being updated.
type pace struct {
	io.Reader
	minimum int64 // bytes in each period
	arrived atomic.Int64
}

func (p *pace) Read(buffer []byte) (int, error) {
	n, err := p.Reader.Read(buffer)
	p.arrived.Add(int64(n))
	return n, err
}

func (p *pace) watch(ctx context.Context, period time.Duration, cancel context.CancelCauseFunc) {
	tick := time.NewTicker(period)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if arrived := p.arrived.Swap(0); arrived < p.minimum {
				cancel(fmt.Errorf("the download is too slow: %d KB arrived in %s", arrived>>10, period))
				return
			}
		}
	}
}

func cmpCause(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

var errTooLarge = errors.New("it is too large")

// allowance counts what is written to the disk. An archive can say that a small part
// of it stands for a very large file.
type allowance struct {
	left, unchecked int64
	room            func(int64) error
}

func (a *allowance) take(size int64) error {
	if size > a.left {
		return errTooLarge
	}
	a.left -= size
	if a.unchecked += size; a.unchecked < 8<<20 {
		return nil
	}
	a.unchecked = 0
	return a.room(size)
}

func (a *allowance) Write(data []byte) (int, error) {
	if err := a.take(int64(len(data))); err != nil {
		return 0, err
	}
	return len(data), nil
}

// unpack writes the files and folders of a .tar.gz. Links are refused, because none of
// the archives has any.
func unpack(archive io.Reader, folder string, allowed *allowance) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	uncompressed, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	files := tar.NewReader(io.LimitReader(uncompressed, 2*mostUnpacked))
	for {
		header, err := files.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(header.Name)
		// An empty file or a folder takes a block too.
		const block = 4096
		if err = allowed.take(max(header.Size, block)); err == nil {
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
		}
		if err != nil {
			return fmt.Errorf("unpack %s: %w", header.Name, err)
		}
	}
}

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
