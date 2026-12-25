package sessionformat

import "encoding/json"

// MessageBubble gives the ID under which clients show the assistant message at
// seq: that of the first visible step of its answer. The events have to start
// where its turn does.
func MessageBubble(events []Event, seq uint64) string {
	state := chatMarksDefinition.Init(Header{}, 0)
	for _, event := range events {
		var err error
		if state, err = chatMarksDefinition.Apply(state, event); err != nil {
			return ""
		}
		if event.Seq == seq {
			var answer chatAnswer
			if event.Type != "assistant/message" || json.Unmarshal(event.Data, &answer) != nil {
				return ""
			}
			return state.bubbles[answer.Message.ID]
		}
	}
	return ""
}
