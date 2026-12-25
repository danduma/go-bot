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
// projects/<folder>/<session>.jsonl of the account. A message is written there before it
// is given to the model, and repeated on our side only afterwards.

// claudeRecord is what a session's file says.
type claudeRecord struct {
	found bool // there is a file, so its id cannot be given to a new conversation
	turns []Turn
}

// holds reports whether a message is in the conversation.
func (r claudeRecord) holds(id string) bool {
	return slices.ContainsFunc(r.turns, func(t Turn) bool {
		return slices.ContainsFunc(t.Messages, func(m HistoryMessage) bool { return m.ID == id })
	})
}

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

// readClaudeRecord reads the file of a session. Claude may write in the account's
// folder, so nothing here follows a link out of it or waits for a pipe.
func readClaudeRecord(account, session string) (claudeRecord, error) {
	var record claudeRecord
	root, err := os.OpenRoot(account)
	if err != nil {
		return record, err
	}
	defer root.Close()
	folders, err := fs.ReadDir(root.FS(), "projects")
	if errors.Is(err, fs.ErrNotExist) {
		return record, nil
	} else if err != nil {
		return record, err
	}
	for _, folder := range folders {
		name := path.Join("projects", folder.Name(), session+".jsonl")
		info, err := root.Stat(name)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		file, err := root.Open(name)
		if err != nil {
			return record, err
		}
		record.found = true
		err = record.read(file)
		_ = file.Close()
		if err != nil {
			return record, err
		}
	}
	return record, nil
}

func (r *claudeRecord) read(file io.Reader) error {
	seen := map[string]bool{}
	answer := "" // the id of the last one, which can have several parts
	lines := bufio.NewReaderSize(file, 256<<10)
	for {
		line, readErr := lines.ReadBytes('\n')
		var row claudeRow
		// The last line is cut short if Claude was killed. Nothing followed from it.
		if slices.ContainsFunc(claudeRowKinds, func(kind []byte) bool { return bytes.Contains(line, kind) }) &&
			json.Unmarshal(line, &row) == nil && row.UUID != "" && !row.Sidechain && !seen[row.UUID] {
			seen[row.UUID] = true
			r.add(row, &answer)
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		} else if readErr != nil {
			return readErr
		}
	}
}

func (r *claudeRecord) add(row claudeRow, answer *string) {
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
		}
		r.turns = append(r.turns, started)
	case row.Type == "attachment" && row.Attachment.Type == "queued_command" && row.Attachment.SourceUUID != "" && turn != nil:
		text, _ := claudeText(row.Attachment.Prompt)
		turn.Messages = append(turn.Messages, HistoryMessage{ID: row.Attachment.SourceUUID, Text: text})
	case row.Type == "assistant" && turn != nil:
		if row.APIError {
			turn.Outcome = Failed
			return
		}
		if text, _ := claudeText(row.Message.Content); text != "" {
			if *answer == row.Message.ID && turn.Final != "" {
				text = turn.Final + text
			}
			turn.Final, *answer = text, row.Message.ID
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
