package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// The checks here start a CLI and go through its opening handshake, or further. They need no
// login and call no model. A new version must pass before Kami uses it, so each
// asks only for what the driver of that CLI cannot do without.

// CheckCodex wants an answer to initialize from the app server.
func CheckCodex(ctx context.Context, env Environment) error {
	return shake(ctx, env, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kami","version":"1"},"capabilities":{"experimentalApi":true}}}`,
		func(line []byte) (bool, error) {
			var answer struct {
				ID     int
				Result *struct{ UserAgent string }
				Error  json.RawMessage
			}
			if json.Unmarshal(line, &answer) != nil || answer.ID != 1 {
				return false, nil
			}
			if answer.Result == nil || answer.Result.UserAgent == "" {
				return false, fmt.Errorf("initialize was answered with %s", shortened(line))
			}
			return true, nil
		}, "app-server")
}

// CheckClaude goes through a turn with all that a task uses: the instructions, Kami's
// tools, and a message that Claude must repeat with its id. Nobody is signed in, so
// Claude Code answers by itself, and nothing leaves the computer.
func CheckClaude(ctx context.Context, env Environment) (err error) {
	s, err := openClaude(ctx, Options{
		Process:   func(context.Context) (Lease, error) { return Lease{Environment: env}, nil },
		Workspace: env.Files, Context: "Kami is trying a new version of you.", Tools: ToolServer{Command: "/bin/false"},
	}, usualTimes)
	if err != nil {
		return err
	}
	defer func() {
		go func() { // Nobody reads the rest.
			for range s.Events() {
			}
		}()
		err = errors.Join(err, s.Close())
	}()
	if s.models == 0 {
		return fail(ProtocolError, "Claude Code named no models", nil)
	}
	message := uuid.NewString()
	if err := s.Send(ctx, Message{ID: message, Text: "Hello"}); err != nil {
		return err
	}
	for applied := false; ; {
		select {
		case event := <-s.Events():
			switch {
			case event.Kind == Applied && event.MessageID == message:
				applied = true
			case event.Kind == TurnEnded && event.Failure != nil && event.Failure.Code == Crashed:
				// The last event says why.
			case event.Kind == TurnEnded && !applied:
				return fail(ProtocolError, "Claude Code ended the turn without repeating the message", nil)
			case event.Kind == TurnEnded && event.Failure != nil && event.Failure.Code == ProtocolError:
				return failed{event.Failure, nil}
			case event.Kind == TurnEnded:
				// After a crash, only this tells which messages Claude has. Turns that it began
				// by itself may follow by now; they have no messages.
				turns, err := s.History(ctx)
				if err != nil || len(turns) == 0 || turns[0].ID != message ||
					slices.ContainsFunc(turns[1:], func(turn Turn) bool { return len(turn.Messages) > 0 }) {
					return fail(ProtocolError, "Claude Code did not record the message where Kami looks for it", err)
				}
				return nil
			case event.Kind == Exited:
				return *s.lost
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// CheckACP wants version 1 of the protocol.
func CheckACP(ctx context.Context, env Environment) error {
	return shake(ctx, env, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`,
		func(line []byte) (bool, error) {
			var answer struct {
				ID     int
				Result struct{ ProtocolVersion int }
			}
			if json.Unmarshal(line, &answer) != nil || answer.ID != 1 {
				return false, nil
			}
			if answer.Result.ProtocolVersion != 1 {
				return false, fmt.Errorf("initialize was answered with %s", shortened(line))
			}
			return true, nil
		}, "acp")
}

// openCodeOperations are those the driver uses.
var openCodeOperations = []struct{ path, method string }{
	{"/api/session", "post"}, {"/api/session/{sessionID}/prompt", "post"}, {"/api/session/{sessionID}/interrupt", "post"},
	{"/api/session/{sessionID}/model", "post"}, {"/api/session/{sessionID}/message", "get"}, {"/api/event", "get"},
}

// CheckOpenCode starts the server and looks for the operations in its own description.
func CheckOpenCode(ctx context.Context, env Environment) error {
	var address string
	return converse(ctx, env, "", func(line []byte) (bool, error) {
		_, rest, found := strings.Cut(string(line), "http://")
		if !found {
			return false, nil
		}
		address = "http://" + strings.TrimSpace(rest)
		return true, nil
	}, func(ctx context.Context) error {
		if _, err := openCodeGet(ctx, env, address+"/api/info"); err != nil {
			return err
		}
		data, err := openCodeGet(ctx, env, address+"/openapi.json")
		if err != nil {
			return err
		}
		var described struct {
			Paths map[string]map[string]json.RawMessage
		}
		if err := json.Unmarshal(data, &described); err != nil {
			return fmt.Errorf("read /openapi.json: %w", err)
		}
		for _, wanted := range openCodeOperations {
			if _, found := described.Paths[wanted.path][wanted.method]; !found {
				return fmt.Errorf("the server has no %s %s any more", strings.ToUpper(wanted.method), wanted.path)
			}
		}
		return nil
	}, "serve", "--hostname", "127.0.0.1", "--port", "0")
}

func openCodeGet(ctx context.Context, env Environment, address string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.SetBasicAuth("opencode", env.Variable("OPENCODE_SERVER_PASSWORD"))
	// Not through a proxy, which the Host may have for everything else.
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err == nil && response.StatusCode != http.StatusOK {
		err = fmt.Errorf("%s was answered with %s: %s", request.URL.Path, response.Status, shortened(data))
	}
	return data, err
}

// shake sends one line and waits for the answer to it.
func shake(ctx context.Context, env Environment, line string, answer func([]byte) (bool, error), arguments ...string) error {
	return converse(ctx, env, line, answer, nil, arguments...)
}

// converse starts a CLI, sends a line, reads until answer is satisfied, and then
// calls more. Afterwards nothing of the CLI is left. If it ended by itself, the error
// is its Exit.
func converse(ctx context.Context, env Environment, line string, answer func([]byte) (bool, error), more func(context.Context) error, arguments ...string) (err error) {
	p, err := Start(env, env.Files, arguments...)
	if err != nil {
		return err
	}
	// Stopping it also ends a ReadLine that would wait for ever.
	stop := context.AfterFunc(ctx, func() { _ = p.Stop(nil) })
	defer func() {
		stop()
		if left := p.Stop(nil); left != nil {
			err = errors.Join(err, left)
		}
	}()
	// A CLI that has already ended says why when it is read.
	var unsent error
	if line != "" {
		unsent = p.WriteLine(ctx, []byte(line))
	}
	for {
		data, readErr := p.ReadLine()
		done, answerErr := answer(data)
		switch {
		case ctx.Err() != nil:
			return fmt.Errorf("the CLI did not answer in time: %w; it wrote: %s", ctx.Err(), p.Stderr())
		case answerErr != nil:
			return answerErr
		case done && more != nil:
			return more(ctx)
		case done:
			return nil
		case errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF):
			_ = p.Stop(nil)
			return errors.Join(p.Exit(), unsent)
		case readErr != nil:
			return readErr
		}
	}
}

func shortened(data []byte) string {
	const limit = 500
	if len(data) <= limit {
		return string(data)
	}
	end := limit
	for end > 0 && !utf8.RuneStart(data[end]) {
		end--
	}
	return string(data[:end]) + "…"
}
