//go:build linux

package executor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"golang.org/x/sys/unix"
)

// The Host works as root and makes every folder, so before a program can run as
// SharedUser its folders are handed over. This happens at every start, because the
// Host writes in them in between.
//
// Another task may be working in the same folder meanwhile and try to have a file
// handed over that is not in it. So nothing here is done by name: each entry is
// opened without following links, looked at, and changed through what was opened.

// deepest ends the descent into folders inside folders, each of which takes an open
// file. The Host makes nothing that deep, but a task could.
const deepest = 200

const (
	mayPass  = 1
	mayWrite = 2
	mayRead  = 4
)

func (a Access) handOver() error {
	for _, path := range slices.Concat(a.Own, a.Write) {
		if err := errors.Join(openWay(path), eachIn(path, give)); err != nil {
			return fmt.Errorf("hand over %s: %w", path, err)
		}
	}
	for _, path := range slices.Concat(a.Read, a.Look) {
		if err := errors.Join(openWay(path), eachIn(path, show)); err != nil {
			return fmt.Errorf("open %s for reading: %w", path, err)
		}
	}
	for _, path := range a.Connect {
		if err := errors.Join(openWay(path), eachIn(path, connect)); err != nil {
			return fmt.Errorf("open the sockets in %s: %w", path, err)
		}
	}
	return nil
}

// give makes an entry the user's own. A file with a second name is left alone,
// since that name can lie outside: `git clone` links the objects of the original.
func give(fd int, stat *unix.Stat_t) error {
	if stat.Uid == SharedUser && stat.Gid == SharedUser {
		return nil
	}
	switch stat.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
	case unix.S_IFREG, unix.S_IFLNK, unix.S_IFIFO, unix.S_IFSOCK:
		if stat.Nlink > 1 {
			return nil
		}
	default:
		return nil // a device
	}
	return unix.Fchownat(fd, "", SharedUser, SharedUser, unix.AT_EMPTY_PATH)
}

// show lets the user read an entry, and run it if its owner can.
func show(fd int, stat *unix.Stat_t) error {
	switch stat.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		return permit(fd, stat, mayRead|mayPass)
	case unix.S_IFREG:
		if stat.Nlink == 1 {
			return permit(fd, stat, mayRead|stat.Mode>>6&mayPass)
		}
	}
	return nil
}

func connect(fd int, stat *unix.Stat_t) error {
	switch stat.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		return permit(fd, stat, mayPass)
	case unix.S_IFSOCK:
		return permit(fd, stat, mayRead|mayWrite)
	}
	return nil
}

// permit gives the user rights through the group, so that no other user of the
// computer gets them. Only where the group already serves someone else does
// everybody get them.
func permit(fd int, stat *unix.Stat_t, rights uint32) error {
	mode := stat.Mode & 0o7777
	switch {
	case stat.Uid == SharedUser:
		rights <<= 6
	case stat.Gid == SharedUser:
		rights <<= 3
	case mode&rights == rights:
		return nil
	case stat.Gid == 0 || mode&0o070 == 0:
		if err := unix.Fchownat(fd, "", -1, SharedUser, unix.AT_EMPTY_PATH); err != nil {
			return err
		}
		rights <<= 3
	}
	if mode&rights == rights {
		return nil
	}
	// The descriptor was opened with O_PATH, which fchmod does not accept.
	return unix.Chmod("/proc/self/fd/"+strconv.Itoa(fd), mode|rights)
}

// openWay lets the user pass through the folders above path. It cannot list them.
func openWay(path string) error {
	for folder := filepath.Dir(path); ; folder = filepath.Dir(folder) {
		fd, err := openPlain(folder)
		if err != nil {
			return err
		}
		var stat unix.Stat_t
		if err = unix.Fstat(fd, &stat); err == nil {
			err = permit(fd, &stat, mayPass)
		}
		_ = unix.Close(fd)
		if err != nil || folder == "/" {
			return err
		}
	}
}

// openPlain opens a path that must not lead through any link.
func openPlain(path string) (int, error) {
	return unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
}

// eachIn calls change for path and, if it is a folder, for everything in it, but
// not for what is mounted there.
func eachIn(path string, change func(int, *unix.Stat_t) error) error {
	fd, err := openPlain(path)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	return changeAll(fd, &stat, deepest, change)
}

func changeAll(fd int, stat *unix.Stat_t, depth int, change func(int, *unix.Stat_t) error) error {
	if err := change(fd, stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR || depth == 0 {
		return nil
	}
	list, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	folder := os.NewFile(uintptr(list), "")
	defer folder.Close()
	names, err := folder.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, name := range names {
		entry, err := unix.Openat2(fd, name, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.EXDEV) {
			continue // removed since, or something else is mounted there
		}
		if err != nil {
			return err
		}
		var found unix.Stat_t
		if err = unix.Fstat(entry, &found); err == nil {
			err = changeAll(entry, &found, depth-1, change)
		}
		_ = unix.Close(entry)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}
