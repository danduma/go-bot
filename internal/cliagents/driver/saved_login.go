package driver

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
)

// loginFiles are where a CLI keeps its login, in the account's folder. OpenCode has it in
// a database and is asked instead.
var loginFiles = map[string][]string{
	"codex":  {"auth.json"},
	"claude": {".credentials.json"},
	"agy":    {".gemini/antigravity-cli/*oauth-token*"},
}

// Claude keeps who is signed in among its settings, which its processes change all the
// time, so only this part of them is put back.
const claudeSettings, claudeWho = ".claude.json", "oauthAccount"

// SavedLogin is the login that an account had before a new one. It is only in memory.
type SavedLogin struct {
	cli         string
	files       map[string][]byte
	who         json.RawMessage
	credentials []openCodeCredential
}

func SaveLogin(ctx context.Context, cli string, env Environment) (*SavedLogin, error) {
	saved := &SavedLogin{cli: cli, files: map[string][]byte{}}
	if cli == "opencode" {
		return saved, withOpenCode(ctx, env, func(ctx context.Context, server *openCode) (err error) {
			saved.credentials, err = server.credentials(ctx)
			return err
		})
	}
	// The CLI may write in this folder. os.Root follows no link that leads out of it.
	root, err := os.OpenRoot(env.Private)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	names, err := loginNames(root, cli)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if saved.files[name], err = root.ReadFile(name); err != nil {
			return nil, err
		}
	}
	if cli == "claude" {
		settings, err := readSettings(root)
		if err != nil {
			return nil, err
		}
		saved.who = settings[claudeWho]
	}
	return saved, nil
}

func loginNames(root *os.Root, cli string) ([]string, error) {
	var all []string
	for _, pattern := range loginFiles[cli] {
		names, err := fs.Glob(root.FS(), pattern)
		if err != nil {
			return nil, err
		}
		all = append(all, names...)
	}
	return all, nil
}

func readSettings(root *os.Root) (map[string]json.RawMessage, error) {
	settings := map[string]json.RawMessage{}
	data, err := root.ReadFile(claudeSettings)
	if errors.Is(err, fs.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return nil, err
	}
	return settings, json.Unmarshal(data, &settings)
}

// Restore puts the login back after another one has taken its place.
func (s *SavedLogin) Restore(ctx context.Context, env Environment) error {
	if s.cli == "opencode" {
		return withOpenCode(ctx, env, func(ctx context.Context, server *openCode) error { return server.backTo(ctx, s.credentials) })
	}
	root, err := os.OpenRoot(env.Private)
	if err != nil {
		return err
	}
	defer root.Close()
	names, err := loginNames(root, s.cli)
	if err != nil {
		return err
	}
	for _, name := range names {
		if _, had := s.files[name]; !had {
			err = errors.Join(err, root.Remove(name))
		}
	}
	for name, data := range s.files {
		// An existing file keeps its owner, by whom the CLI may read it.
		err = errors.Join(err, root.WriteFile(name, data, 0o600))
	}
	if s.cli == "claude" {
		settings, readErr := readSettings(root)
		if readErr != nil {
			return errors.Join(err, readErr)
		}
		if delete(settings, claudeWho); s.who != nil {
			settings[claudeWho] = s.who
		}
		data, encodeErr := json.MarshalIndent(settings, "", "  ")
		if encodeErr != nil {
			return errors.Join(err, encodeErr)
		}
		err = errors.Join(err, root.WriteFile(claudeSettings, data, 0o600))
	}
	return err
}

// Forget is for after the new login has proven good. OpenCode keeps both, and the other
// CLIs have replaced theirs.
func (s *SavedLogin) Forget(ctx context.Context, env Environment) error {
	if s.cli != "opencode" || len(s.credentials) == 0 {
		return nil
	}
	return withOpenCode(ctx, env, func(ctx context.Context, server *openCode) error {
		now, err := server.credentials(ctx)
		if err != nil {
			return err
		}
		replaced := map[string]bool{}
		for _, credential := range now {
			if !among(s.credentials, credential.ID) {
				replaced[credential.IntegrationID] = true
			}
		}
		return server.forget(ctx, slices.DeleteFunc(slices.Clone(s.credentials), func(c openCodeCredential) bool { return !replaced[c.IntegrationID] }))
	})
}
