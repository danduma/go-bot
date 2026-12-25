package host

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/google/uuid"
	"kami/harness/failure"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/proactive"
)

// upkeepDue runs once a day on the service's driver, as everything here does.
func (b *backgroundService) upkeepDue(ctx context.Context) (bool, error) {
	if b.memory == nil {
		return false, nil
	}
	var err error
	b.upkeep, err = b.memory.DueUpkeep(ctx)
	return len(b.upkeep) > 0, err
}

func (b *backgroundService) upkeepMessage() json.RawMessage {
	changed, _ := json.Marshal(b.upkeep)
	message, _ := json.Marshal(map[string]any{
		"id": uuid.NewString(), "role": "user",
		"source":  map[string]any{"kind": "proactive-wake", "id": memory.UpkeepID, "form": "notice", "summary": string(proactive.UpkeepWake), "changed": b.upkeep},
		"content": []map[string]string{{"type": "text", "text": proactive.UpkeepInstruction + "\nNew, changed or removed since the last time: " + string(changed)}},
	})
	return message
}

// startUpkeep comes before every turn, because one can take the message of an upkeep
// that was interrupted. That message names the notes as they were found then.
func (b *backgroundService) startUpkeep(next json.RawMessage) error {
	if b.memory == nil {
		return nil
	}
	var message struct{ Source struct{ Changed []string } }
	if err := json.Unmarshal(next, &message); err != nil {
		return err
	}
	return b.memory.StartUpkeep(message.Source.Changed)
}

// finishUpkeep reports whether the last turn was an upkeep. If that cannot be saved, the
// next one looks at the same notes again.
func (b *backgroundService) finishUpkeep(ctx context.Context, events []sessionformat.Event) bool {
	if b.memory == nil || !upkeepTurn(events) {
		return false
	}
	if err := b.memory.FinishUpkeep(); err != nil {
		slog.Error("remember the upkeep", "error", err)
		failure.Report(ctx, err, "remembering which notes are in order")
	}
	return true
}

// upkeepTurn reads the message that the last completed turn answered.
func upkeepTurn(events []sessionformat.Event) bool {
	ended := false
	for i := len(events) - 1; i >= 0; i-- {
		switch events[i].Type {
		case "turn/end":
			if ended {
				return false
			}
			ended = true
		case "user/message":
			var message struct{ Source struct{ Kind, ID string } }
			if json.Unmarshal(events[i].Data, &message) == nil && message.Source.Kind == "proactive-wake" && message.Source.ID == memory.UpkeepID {
				return true
			}
		}
	}
	return false
}
