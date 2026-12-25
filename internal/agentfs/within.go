package agentfs

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrOutside is the answer for a path outside the folder to which a simulation
// limits its tools. sim/kamisim/checks.py looks for this text.
var ErrOutside = errors.New("this path is outside the workspace, and in this simulation tools can use only the workspace")

// Limit sees each path that a tool is about to use, as an absolute one. It
// refuses it, or returns it with every link in it followed. Only a simulation
// has one, because it runs without the container that is the boundary otherwise.
type Limit func(path string) (string, error)

// Inside follows every link in path and reports ErrOutside unless that leads to
// something in folder. What does not exist yet counts where it would be.
func Inside(folder, path string) (string, error) {
	folder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", ErrOutside
	}
	real, err := followed(path, 0)
	if err != nil {
		return "", ErrOutside
	}
	if relative, err := filepath.Rel(folder, real); err != nil || !filepath.IsLocal(relative) {
		return "", ErrOutside
	}
	return real, nil
}

func followed(path string, links int) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err == nil || !errors.Is(err, os.ErrNotExist) || links > 40 {
		return real, err
	}
	folder, err := followed(filepath.Dir(path), links+1)
	if err != nil {
		return "", err
	}
	path = filepath.Join(folder, filepath.Base(path))
	target, err := os.Readlink(path)
	if err != nil {
		return path, nil // Nothing is there.
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(folder, target)
	}
	return followed(target, links+1)
}
