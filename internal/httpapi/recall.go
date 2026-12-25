package httpapi

import (
	"encoding/json"
	"strconv"

	"kami/harness/recall"
	sessionformat "kami/harness/session"
)

type recallRecord struct {
	Sequence uint64        `json:"sequence"`
	Turn     uint64        `json:"turn"`
	Owner    string        `json:"owner"`
	Result   recall.Result `json:"result"`
}

// sessionRecallRecords lists what entered each reply, or those of one turn.
func sessionRecallRecords(events []sessionformat.Event, turn string) []recallRecord {
	records := []recallRecord{}
	var current struct{ Turn uint64 }
	for _, event := range events {
		if event.Type == "turn/start" {
			_ = json.Unmarshal(event.Data, &current)
		}
		if turn != "" && turn != strconv.FormatUint(current.Turn, 10) {
			continue
		}
		if event.Type != "user/message" {
			continue
		}
		var message struct {
			Source struct {
				Kind, Owner string
				Result      recall.Result
			}
		}
		if json.Unmarshal(event.Data, &message) != nil || message.Source.Kind != "memory-recall" {
			continue
		}
		records = append(records, recallRecord{event.Seq, current.Turn, message.Source.Owner, message.Source.Result})
	}
	return records
}
