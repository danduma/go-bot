package httpapi

import (
	"encoding/json"
	"path"
	"slices"
	"strconv"
	"strings"

	"kami/harness/recall"
	sessionformat "kami/harness/session"
)

type recallRecord struct {
	Sequence uint64        `json:"sequence"`
	Turn     uint64        `json:"turn"`
	Owner    string        `json:"owner"`
	Result   recall.Result `json:"result"`
	// Read are the notes that Kami looked up itself while it answered.
	Read []recallRead `json:"read,omitempty"`
}

type recallRead struct {
	Path  string `json:"path"`
	Title string `json:"title,omitempty"`
	// How is read for a whole note, or search for lines of it among the results.
	How string `json:"how"`
}

// add keeps one entry for each note. Reading it whole says more than finding it.
func (r *recallRecord) add(read recallRead) {
	at := slices.IndexFunc(r.Read, func(old recallRead) bool { return old.Path == read.Path })
	switch {
	case read.Path == "":
	case at < 0:
		r.Read = append(r.Read, read)
	case read.How == "read":
		r.Read[at] = read
	}
}

type recallCall struct{ name, arguments string }

// recallReads gives the notes that one finished call has shown to the model.
func recallReads(call recallCall, text string, fromMemory bool) []recallRead {
	var args struct{ Action, Path string }
	if json.Unmarshal([]byte(call.arguments), &args) != nil {
		return nil
	}
	switch {
	case call.name == "memory" && args.Action == "read":
		var note recallRead
		if json.Unmarshal([]byte(text), &note) != nil || note.Path == "" { // A long result is cut off.
			note = recallRead{Path: args.Path}
		}
		note.How = "read"
		return []recallRead{note}
	case call.name == "memory" && args.Action == "search":
		var found struct{ Notes []recallRead }
		_ = json.Unmarshal([]byte(text), &found)
		for i := range found.Notes {
			found.Notes[i].How = "search"
		}
		return found.Notes
	case call.name == "readfile" && fromMemory:
		name := path.Clean(args.Path)
		if at := strings.LastIndex(name, "/memory/"); at >= 0 {
			name = name[at+len("/memory/"):]
		}
		return []recallRead{{Path: strings.TrimPrefix(name, "memory/"), How: "read"}}
	}
	return nil
}

// sessionRecallRecords lists what entered each reply, or those of one turn.
func sessionRecallRecords(events []sessionformat.Event, turn string) []recallRecord {
	records := []recallRecord{}
	calls := map[string]recallCall{}
	var current struct{ Turn uint64 }
	for _, event := range events {
		if event.Type == "turn/start" {
			_ = json.Unmarshal(event.Data, &current)
			clear(calls)
		}
		if turn != "" && turn != strconv.FormatUint(current.Turn, 10) {
			continue
		}
		switch event.Type {
		case "assistant/message":
			var data struct {
				Message struct {
					Content []struct{ Type, ID, Name, Arguments string }
				}
			}
			if json.Unmarshal(event.Data, &data) != nil {
				continue
			}
			for _, block := range data.Message.Content {
				if block.Type == "tool-call" {
					calls[block.ID] = recallCall{block.Name, block.Arguments}
				}
			}
		case "tool/result":
			var data struct {
				Message struct {
					ToolCallID string
					IsError    bool
					Source     struct{ MemoryRead bool }
					Content    []struct{ Type, Text string }
				}
			}
			if json.Unmarshal(event.Data, &data) != nil {
				continue
			}
			call, ok := calls[data.Message.ToolCallID]
			delete(calls, data.Message.ToolCallID)
			if !ok || data.Message.IsError || len(records) == 0 || records[len(records)-1].Turn != current.Turn {
				continue
			}
			var text strings.Builder
			for _, block := range data.Message.Content {
				text.WriteString(block.Text)
			}
			for _, read := range recallReads(call, text.String(), data.Message.Source.MemoryRead) {
				records[len(records)-1].add(read)
			}
		case "user/message":
			var message struct {
				Source struct {
					Kind, Owner string
					Result      recall.Result
				}
			}
			if json.Unmarshal(event.Data, &message) != nil || message.Source.Kind != "memory-recall" {
				continue
			}
			records = append(records, recallRecord{Sequence: event.Seq, Turn: current.Turn, Owner: message.Source.Owner, Result: message.Source.Result})
		}
	}
	return records
}
