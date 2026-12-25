package driver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// Claude Code records a conversation as it goes, one line of JSON for each step, in
// projects/<folder>/<session>.jsonl of the account. It writes a line some hundredths of a
// second after the step, also after it has repeated the message to us and the model has
// begun to answer. If it is killed before that, the conversation does not have the
// message. So only the record says that a message is in the conversation.

// claudeRecord is what a session's file says.
type claudeRecord struct {
	account, session string
	found            bool // there is a file, so its id cannot be given to a new conversation
	turns            []Turn
	ids              map[string]bool  // of the messages
	seen             map[string]bool  // rows
	read             map[string]int64 // how much of each file
	answer           string           // the id of the last one, which can have several parts
}

func readClaudeRecord(account, session string) (*claudeRecord, error) {
	r := &claudeRecord{account: account, session: session, ids: map[string]bool{}, seen: map[string]bool{}, read: map[string]int64{}}
	return r, r.refresh()
}

// holds reports whether a message is in the conversation.
func (r *claudeRecord) holds(id string) bool { return r.ids[id] }

type claudeRow struct {
	Type       string
	UUID       string
	Merged     []string `json:"mergedSendUuids"`
	Sidechain  bool     `json:"isSidechain"` // of a helper that Claude started itself
	Meta       bool     `json:"isMeta"`
	Summary    bool     `json:"isCompactSummary"`
	TurnOrigin string
	APIError   bool `json:"isApiErrorMessage"`
	Message    struct {
		ID         string
		Content    json.RawMessage
		StopReason string `json:"stop_reason"`
	}
	Attachment struct {
		Type       string
		Prompt     json.RawMessage
		SourceUUID string `json:"source_uuid"`
	}
}

// claudeRowKinds are the only lines worth decoding. Others repeat whole requests.
var claudeRowKinds = [][]byte{[]byte(`"type":"user"`), []byte(`"type":"assistant"`), []byte(`"type":"queued_command"`)}

// refresh reads what was added. Claude may write in the account's folder, so nothing
// here follows a link out of it or waits for a pipe.
func (r *claudeRecord) refresh() error {
	root, err := os.OpenRoot(r.account)
	if err != nil {
		return err
	}
	defer root.Close()
	folders, err := fs.ReadDir(root.FS(), "projects")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	for _, folder := range folders {
		name := path.Join("projects", folder.Name(), r.session+".jsonl")
		info, err := root.Stat(name)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		r.found = true
		if info.Size() == r.read[name] {
			continue
		}
		file, err := root.Open(name)
		if err != nil {
			return err
		}
		if _, err = file.Seek(r.read[name], io.SeekStart); err == nil {
			err = r.readFrom(file, name)
		}
		_ = file.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *claudeRecord) readFrom(file io.Reader, name string) error {
	lines := bufio.NewReaderSize(file, 256<<10)
	for {
		line, readErr := lines.ReadBytes('\n')
		var row claudeRow
		// The last line is cut short if Claude was killed, or is still being written.
		if slices.ContainsFunc(claudeRowKinds, func(kind []byte) bool { return bytes.Contains(line, kind) }) &&
			json.Unmarshal(line, &row) == nil && row.UUID != "" && !row.Sidechain && !r.seen[row.UUID] {
			r.seen[row.UUID] = true
			r.add(row)
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		} else if readErr != nil {
			return readErr
		}
		r.read[name] += int64(len(line))
	}
}

func (r *claudeRecord) add(row claudeRow) {
	var turn *Turn
	if len(r.turns) > 0 {
		turn = &r.turns[len(r.turns)-1]
	}
	switch {
	case row.Type == "user" && !row.Meta && !row.Summary:
		text, result := claudeText(row.Message.Content)
		if result {
			return
		}
		if strings.HasPrefix(text, "[Request interrupted by user") {
			if turn != nil {
				turn.Outcome = Cancelled
			}
			return
		}
		// Messages that waited together become one. Its text holds all of them.
		started := Turn{ID: row.UUID}
		if row.TurnOrigin != "task_notification" {
			for _, id := range row.Merged {
				started.Messages = append(started.Messages, HistoryMessage{ID: id})
			}
			started.Messages = append(started.Messages, HistoryMessage{ID: row.UUID, Text: text})
			started.ID = started.Messages[0].ID
			for _, message := range started.Messages {
				r.ids[message.ID] = true
			}
		}
		r.turns = append(r.turns, started)
	case row.Type == "attachment" && row.Attachment.Type == "queued_command" && row.Attachment.SourceUUID != "" && turn != nil:
		text, _ := claudeText(row.Attachment.Prompt)
		r.ids[row.Attachment.SourceUUID] = true
		turn.Messages = append(turn.Messages, HistoryMessage{ID: row.Attachment.SourceUUID, Text: text})
	case row.Type == "assistant" && turn != nil:
		if row.APIError {
			turn.Outcome = Failed
			return
		}
		if text, _ := claudeText(row.Message.Content); text != "" {
			if r.answer == row.Message.ID && turn.Final != "" {
				text = turn.Final + text
			}
			turn.Final, r.answer = text, row.Message.ID
		}
		turn.Outcome = ""
		if reason := row.Message.StopReason; reason != "" && reason != "tool_use" && reason != "pause_turn" {
			turn.Outcome = Completed
		}
	}
}

// claudeText returns the text of a message, and whether it holds the result of a tool.
func claudeText(content json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text, false
	}
	var blocks []claudeBlock
	_ = json.Unmarshal(content, &blocks)
	var all []string
	for _, block := range blocks {
		if block.Type == "tool_result" {
			return "", true
		}
		if block.Text != "" {
			all = append(all, block.Text)
		}
	}
	return strings.Join(all, "\n"), false
}
