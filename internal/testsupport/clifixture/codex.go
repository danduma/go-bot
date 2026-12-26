package clifixture

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// ScriptVariable names the answers of a stand-in for `codex app-server` that no recording
// could foresee, because a whole Host talks to it. The file holds a list of Lines and is
// read again for each message. CODEX_HOME is where it keeps its conversations.
const ScriptVariable = "CLIFIXTURE_SCRIPT"

// Line is what the stand-in makes of a message. The first one that fits counts; without
// any it repeats the message.
type Line struct {
	When    string `json:"when"`              // is in the message; empty for all of them
	Answer  string `json:"answer,omitempty"`  // what it says at the end
	Failure string `json:"failure,omitempty"` // why the turn fails instead
}

// ReadScript returns no lines if there is no file.
func ReadScript(path string) (lines []Line, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &lines)
	}
	return lines, err
}

type codexRequest struct {
	ID     *int   `json:"id"`
	Method string `json:"method"`
	Params struct {
		ThreadID      string           `json:"threadId"`
		SortDirection string           `json:"sortDirection"`
		Limit         int              `json:"limit"`
		MessageID     string           `json:"clientUserMessageId"`
		Input         []map[string]any `json:"input"`
	} `json:"params"`
}

type codexStandIn struct {
	script, home string
	out          *json.Encoder
}

// serveCodex answers each message in a turn that ends at once, so none can join one.
func serveCodex(script, home string, in io.Reader, out io.Writer) error {
	c := codexStandIn{script: script, home: home, out: json.NewEncoder(out)}
	for lines := bufio.NewReader(in); ; {
		line, err := lines.ReadBytes('\n')
		if errors.Is(err, io.EOF) && len(line) == 0 {
			return nil
		}
		if err != nil {
			return err
		}
		var request codexRequest
		if err := json.Unmarshal(line, &request); err != nil {
			return err
		}
		if request.ID == nil {
			continue
		}
		if err := c.serve(request); err != nil {
			return err
		}
	}
}

func (c codexStandIn) serve(r codexRequest) error {
	answer := func(result any) error { return c.out.Encode(map[string]any{"id": r.ID, "result": result}) }
	refuse := func(code int, why string) error {
		return c.out.Encode(map[string]any{"id": r.ID, "error": map[string]any{"code": code, "message": why}})
	}
	thread := map[string]any{"thread": map[string]any{"id": r.Params.ThreadID}}
	switch r.Method {
	case "initialize":
		return answer(map[string]any{})
	case "thread/start":
		id := uuid.NewString()
		if err := c.save(id, []any{}); err != nil {
			return err
		}
		return answer(map[string]any{"thread": map[string]any{"id": id}})
	}
	turns, err := c.turns(r.Params.ThreadID)
	if errors.Is(err, os.ErrNotExist) {
		return refuse(-32600, "no rollout found for thread id "+r.Params.ThreadID)
	}
	if err != nil {
		return err
	}
	switch r.Method {
	case "thread/resume":
		return answer(thread)
	case "thread/turns/list":
		if r.Params.SortDirection == "desc" {
			slices.Reverse(turns)
		}
		if r.Params.Limit > 0 {
			turns = turns[:min(len(turns), r.Params.Limit)]
		}
		return answer(map[string]any{"data": turns})
	case "thread/delete":
		if err := os.Remove(c.path(r.Params.ThreadID)); err != nil {
			return err
		}
		return answer(map[string]any{})
	case "turn/start":
		return c.turn(r, turns, answer)
	case "turn/steer", "turn/interrupt":
		return refuse(-32600, "no active turn")
	}
	return refuse(-32601, "the stand-in has no method "+r.Method)
}

func (c codexStandIn) turn(r codexRequest, turns []any, answer func(any) error) error {
	var texts []string
	for _, part := range r.Params.Input {
		if text, _ := part["text"].(string); text != "" {
			texts = append(texts, text)
		}
	}
	said := strings.Join(texts, "\n")
	lines, err := ReadScript(c.script)
	if err != nil {
		return fmt.Errorf("read the script: %w", err)
	}
	line := Line{Answer: "You wrote: " + said}
	if at := slices.IndexFunc(lines, func(l Line) bool { return strings.Contains(said, l.When) }); at >= 0 {
		line = lines[at]
	}
	id := fmt.Sprintf("turn-%d", len(turns)+1)
	message := map[string]any{"type": "userMessage", "id": id + "-user", "clientId": r.Params.MessageID, "content": r.Params.Input}
	items, turn := []any{message}, map[string]any{"id": id, "status": "completed"}
	if line.Failure != "" {
		turn["status"], turn["error"] = "failed", map[string]any{"message": line.Failure}
	} else {
		items = append(items, map[string]any{"type": "agentMessage", "id": id + "-answer", "text": cmp.Or(line.Answer, "Done.")})
	}
	// Kept before anybody hears of it, so whoever asks after a crash gets the same.
	kept := map[string]any{"items": items}
	for name, value := range turn {
		kept[name] = value
	}
	if err := c.save(r.Params.ThreadID, append(turns, kept)); err != nil {
		return err
	}
	tell := func(method string, params map[string]any) error {
		params["threadId"] = r.Params.ThreadID
		return c.out.Encode(map[string]any{"method": method, "params": params})
	}
	if err := errors.Join(answer(map[string]any{"turn": map[string]any{"id": id}}), tell("turn/started", map[string]any{"turn": map[string]any{"id": id}})); err != nil {
		return err
	}
	for _, item := range items {
		if err := tell("item/completed", map[string]any{"turnId": id, "item": item}); err != nil {
			return err
		}
	}
	return tell("turn/completed", map[string]any{"turn": turn})
}

func (c codexStandIn) path(thread string) string {
	return filepath.Join(c.home, "sessions", filepath.Base(thread)+".json")
}

func (c codexStandIn) turns(thread string) (turns []any, err error) {
	data, err := os.ReadFile(c.path(thread))
	if err == nil {
		err = json.Unmarshal(data, &turns)
	}
	return turns, err
}

func (c codexStandIn) save(thread string, turns []any) error {
	path := c.path(thread)
	data, err := json.Marshal(turns)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = os.WriteFile(path+".part", data, 0o600)
	}
	if err == nil {
		err = os.Rename(path+".part", path)
	}
	return err
}
