package cliagents

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"kami/internal/durablefs"
)

// The CLI may write in its account's folder and in its view of the home, so it
// can put a link in place of anything there. Everything here goes through
// os.Root, which refuses to follow a link that leads out.

// mergedFolders are shared between programs. A CLI that moves its home needs its
// own folder in some of them and the owner's other folders beside it.
var mergedFolders = []string{".agents", ".cache", ".config", ".local", ".local/share", ".local/state"}

// openView makes the home that agy and OpenCode see: links to everything in the
// shared home, so that Git, SSH and other tools find their settings, but the
// account's folders in place of the CLI's own.
func (e Environments) openView(view, home, account string, spec Spec, shared bool) error {
	if err := errors.Join(durablefs.EnsureDirectory(view), durablefs.EnsureDirectory(home)); err != nil {
		return err
	}
	target, err := os.OpenRoot(view)
	if err != nil {
		return err
	}
	defer target.Close()
	source, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer source.Close()
	private, err := os.OpenRoot(account)
	if err != nil {
		return err
	}
	defer private.Close()

	links := map[string]string{} // what each name in the view leads to
	for _, folder := range spec.Folders {
		if err := makeFolder(private, folder); err != nil {
			return err
		}
		links[folder] = filepath.Join(account, folder)
	}
	// Skills that lie in the CLI's own folder are linked there instead.
	inFolder := slices.ContainsFunc(spec.Folders, func(folder string) bool {
		relative, err := filepath.Rel(folder, spec.Skills)
		return err == nil && filepath.IsLocal(relative)
	})
	if inFolder {
		if err := linkSkills(account, spec.Skills, e.Folders.Skills(), shared); err != nil {
			return err
		}
	} else if !shared {
		links[spec.Skills] = e.Folders.Skills()
	}
	for _, folder := range append([]string{"."}, mergedFolders...) {
		if err := makeFolder(target, folder); err != nil {
			return err
		}
		entries, err := fs.ReadDir(source.FS(), folder)
		if err != nil {
			continue // The home has no such folder, or a link out of it in its place.
		}
		for _, entry := range entries {
			name := filepath.Join(folder, entry.Name())
			if _, own := links[name]; !own && !slices.Contains(mergedFolders, name) {
				links[name] = filepath.Join(home, name)
			}
		}
	}
	// Links to what has gone from the home would only confuse.
	for _, folder := range append([]string{"."}, mergedFolders...) {
		entries, err := fs.ReadDir(target.FS(), folder)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := filepath.Join(folder, entry.Name())
			if _, wanted := links[name]; !wanted && entry.Type() == fs.ModeSymlink {
				if err := target.Remove(name); err != nil {
					return err
				}
			}
		}
	}
	for name, destination := range links {
		if err := link(target, name, destination, slices.Contains(spec.Folders, name) || name == spec.Skills); err != nil {
			return err
		}
	}
	return nil
}

// linkSkills makes the skills installed in Kami appear in a CLI's folder. A task
// from a channel cannot read them, and gets no link that would only fail.
func linkSkills(folder, name, skills string, shared bool) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	if shared {
		if info, err := root.Lstat(name); err == nil && info.Mode().Type() == fs.ModeSymlink {
			return root.Remove(name)
		}
		return nil
	}
	if err := makeFolder(root, filepath.Dir(name)); err != nil {
		return err
	}
	return link(root, name, skills, true)
}

// makeFolder makes sure that name is a real folder, and not a link to one.
func makeFolder(root *os.Root, name string) error {
	if name == "." {
		return nil
	}
	if err := makeFolder(root, filepath.Dir(name)); err != nil {
		return err
	}
	info, err := root.Lstat(name)
	if err == nil && info.IsDir() {
		return nil
	}
	if err == nil {
		err = clear(root, name, info)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return root.Mkdir(name, 0o700)
}

// link makes name lead to destination. What the CLI itself put there stays,
// unless the name is needed.
func link(root *os.Root, name, destination string, needed bool) error {
	info, err := root.Lstat(name)
	if err == nil {
		if current, linkErr := root.Readlink(name); linkErr == nil && current == destination {
			return nil
		}
		if !needed && info.Mode().Type() != fs.ModeSymlink {
			return nil
		}
		if err := clear(root, name, info); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return root.Symlink(destination, name)
}

// clear frees a name. Links are removed; anything else gets another name, because
// Kami deletes nothing that it did not make.
func clear(root *os.Root, name string, info fs.FileInfo) error {
	if info.Mode().Type() == fs.ModeSymlink {
		return root.Remove(name)
	}
	return root.Rename(name, name+".set-aside-"+strings.ToLower(rand.Text()[:6]))
}
