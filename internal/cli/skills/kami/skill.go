// Package kami supplies the bundled skill to the command and CLI discovery.
package kami

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"path/filepath"

	"kami/harness/skills"
	"kami/internal/durablefs"
)

//go:embed SKILL.md
var document string

// Content is also printed by kami skills get kami.
func Content() string { return document }

// Install publishes the bundle through the shared skills directory. Existing
// definitions and even incomplete user bundles belong to the owner.
func Install(directory string) error {
	if err := durablefs.EnsureDirectory(directory); err != nil {
		return err
	}
	target := filepath.Join(directory, "kami")
	if _, err := os.Lstat(target); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	registry := skills.Registry{CustomDirs: []string{directory}}
	if _, found, err := registry.Find(context.Background(), skills.Lookup{}, "kami"); err != nil || found {
		return err
	}
	// Stage beside the discovery root so a half-written skill is never listed.
	stage, err := os.MkdirTemp(filepath.Dir(directory), ".kami-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	file, err := os.OpenFile(filepath.Join(stage, "SKILL.md"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(document)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := durablefs.SyncDirectory(stage); err != nil {
		return err
	}
	// Another worker may have installed the bundle while this one staged it.
	if _, err := os.Lstat(target); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(stage, target); err != nil {
		if _, statErr := os.Lstat(target); statErr == nil {
			return nil
		}
		return err
	}
	return durablefs.SyncDirectory(directory)
}
