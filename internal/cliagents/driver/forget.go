package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
)

// The names that the CLIs give to conversations. They become arguments and names of files.
var conversationID = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z_-]{0,127}$`)

// Forget deletes one conversation of an account for good. No process may have it open. It
// needs no model. A conversation that is not there, or not any more, is no error.
func Forget(ctx context.Context, cli string, env Environment, id string) error {
	if !conversationID.MatchString(id) {
		return errors.New("invalid conversation")
	}
	switch cli {
	case "codex":
		return forgetCodex(ctx, env, id)
	case "claude":
		return forgetClaude(env.Private, id)
	case "agy":
		return forgetAgy(ctx, env, id)
	case "opencode":
		return forgetOpenCode(ctx, env, id)
	}
	return fmt.Errorf("unknown agent %s", cli)
}

func forgetCodex(ctx context.Context, env Environment, id string) error {
	err := catalogueLines(ctx, env, []string{"app-server"}, func(c *catalogue) error {
		if err := c.greetCodex(); err != nil {
			return err
		}
		return c.call("thread/delete", object{"threadId": id}, &json.RawMessage{})
	})
	// Codex writes nothing down for a conversation without a message.
	if err != nil && (strings.Contains(err.Error(), "no rollout found") || strings.Contains(err.Error(), "thread not found")) {
		return nil
	}
	return err
}

// forgetClaude removes the files itself, because Claude Code can only delete everything
// of a folder. Next to the record can be a folder with the same name, for its helpers and
// long results.
func forgetClaude(account, id string) error {
	root, err := os.OpenRoot(account)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	defer root.Close()
	names := []string{path.Join("file-history", id), path.Join("session-env", id), path.Join("tasks", id), path.Join("debug", id+".txt")}
	folders, err := fs.ReadDir(root.FS(), "projects")
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	for _, folder := range folders {
		names = append(names, path.Join("projects", folder.Name(), id), path.Join("projects", folder.Name(), id+".jsonl"))
	}
	for _, name := range names {
		if gone := root.RemoveAll(name); gone != nil && !errors.Is(gone, fs.ErrNotExist) {
			err = errors.Join(err, gone)
		}
	}
	return err
}

func forgetAgy(ctx context.Context, env Environment, id string) error {
	_, err := answerOf(ctx, env, "conversations", "clean", "--yes", id)
	if err != nil && !strings.Contains(err.Error(), id+`" not found`) {
		return err
	}
	// It leaves the folder with the plans, notes and log of the conversation.
	root, err := os.OpenRoot(env.Private)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.RemoveAll(path.Join(".gemini", "antigravity-cli", "brain", id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// OpenCode also deletes the conversations of its own helpers.
func forgetOpenCode(ctx context.Context, env Environment, id string) error {
	return withOpenCode(ctx, env, func(ctx context.Context, server *openCode) error {
		err := server.do(ctx, http.MethodDelete, "/api/session/"+url.PathEscape(id), nil, nil)
		var answer *openCodeAnswer
		if errors.As(err, &answer) && answer.Tag == "SessionNotFoundError" {
			return nil
		}
		return err
	})
}
