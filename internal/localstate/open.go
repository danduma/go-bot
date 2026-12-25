package localstate

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"golang.org/x/sys/unix"
)

// OpenPrivate opens a file that only the Host may read, for reading. An owner's agent
// can change the mode of such a file, though not read it, and that must not keep the
// Host from starting. So a wrong mode is corrected. A link, another user's file and
// anything that is not a file are refused, because the Host never makes those.
func OpenPrivate(path string) (*os.File, error) {
	// O_NONBLOCK: a pipe would otherwise hold up the Host for ever.
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	var stat unix.Stat_t
	if err = unix.Fstat(int(file.Fd()), &stat); err == nil {
		switch mode := uint32(stat.Mode); {
		case mode&unix.S_IFMT != unix.S_IFREG:
			err = fmt.Errorf("%s is not a regular file", path)
		case int(stat.Uid) != os.Geteuid():
			err = fmt.Errorf("%s belongs to another user", path)
		case mode&0o077 != 0:
			slog.Warn("a private file could be read or changed by others; its mode is corrected", "file", path, "mode", fmt.Sprintf("%04o", mode&0o7777))
			err = file.Chmod(0o600)
		}
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}
