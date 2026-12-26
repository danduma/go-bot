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

//go:embed skills/app-builder
var appBuilderFiles embed.FS

func seedAppBuilder(home, agents string) error {
	if err := seedBundledAppSkill(home, agents, "app-builder", ".app-builder-initialized"); err != nil {
		return err
	}
	return shareAppBuilder(home, agents)
}

// shareAppBuilder gives the CLI agents, which change the Apps, the skill that Kami has. They
// can read only the shared skills. Like Kami's own it is copied once, so that what the owner
// changes or deletes stays so.
func shareAppBuilder(home, agents string) error {
	if agents == "" {
		return nil
	}
	marker := filepath.Join(home, ".app-builder-shared")
	if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	folder := filepath.Join(agents, "skills")
	if err := durablefs.EnsureDirectory(folder); err != nil {
		return err
	}
	target := filepath.Join(folder, "app-builder")
	if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
		bundle := os.DirFS(filepath.Join(home, "skills", "app-builder"))
		if _, err := fs.Stat(bundle, "SKILL.md"); errors.Is(err, os.ErrNotExist) {
			if bundle, err = fs.Sub(appBuilderFiles, "skills/app-builder"); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		stage, err := os.MkdirTemp(agents, ".app-builder-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		if err := errors.Join(copySkillCreator(bundle, stage), os.Rename(stage, target), durablefs.SyncDirectory(folder)); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return errors.Join(os.WriteFile(marker, nil, 0o600), durablefs.SyncDirectory(home))
}

func seedBundledAppSkill(home, agents, name, marker string) error {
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
			bundle, err := fs.Sub(appBuilderFiles, "skills/"+name)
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
