package host

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"kami/harness/skills"
	"kami/internal/durablefs"
)

//go:embed skills/space-builder
var spaceBuilderFiles embed.FS

func seedSpaceBuilder(home, agents string) error {
	return seedBundledSpaceSkill(home, agents, "space-builder", ".space-builder-initialized")
}

func seedBundledSpaceSkill(home, agents, name, marker string) error {
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err = root.Stat(marker); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = durablefs.EnsureDirectory(filepath.Join(home, "skills")); err != nil {
		return err
	}
	registry := skills.Registry{DSHHome: home, AgentsHome: agents}
	_, exists, err := registry.Find(context.Background(), skills.Lookup{}, name)
	if err != nil {
		return err
	}
	if !exists {
		if err = durablefs.EnsureDirectory(filepath.Join(home, "skills")); err != nil {
			return err
		}
		target := "skills/" + name
		if _, err = root.Lstat(target); errors.Is(err, os.ErrNotExist) {
			stage, err := os.MkdirTemp(home, "."+name+"-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(stage)
			bundle, err := fs.Sub(spaceBuilderFiles, "skills/"+name)
			if err != nil {
				return err
			}
			if err = copySkillCreator(bundle, stage); err != nil {
				return err
			}
			if err = root.Rename(filepath.Base(stage), target); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	if err = durablefs.SyncDirectory(filepath.Join(home, "skills")); err != nil {
		return err
	}
	f, err := root.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close(), durablefs.SyncDirectory(home))
}
