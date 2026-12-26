package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"kami/harness/agent"
	"kami/harness/schedule"
	"kami/internal/cards"
	"kami/thirdparty/accounts"
)

// ShowCard puts a card in the chat. The card is kept in the metadata of the result,
// so it is there again after a restart.
type ShowCard struct {
	Tasks     *schedule.Service
	Delegated bool // Used by a helper, which has no chat with the owner.
}

func (ShowCard) Spec() agent.ToolSpec {
	return agent.ToolSpec{
		Name: "show_card",
		Description: "Show a card in the chat where tapping or looking is easier than reading. Choice: options to pick from, when you do not need the answer to continue this turn. " +
			"Days: the events of a day or a week. Schedule: an existing scheduled task, which the user can pause or run from the card. " +
			"Connect: a service the user has to connect before you can go on. Its ID is one of: " + strings.Join(serviceIDs(), ", ") + ". It explains itself and you go on by yourself once the user has connected, so end your turn without explaining it and do not ask them to tell you. " +
			"Do not repeat the card in your reply. A tap reaches you as a message from the user. " +
			"A card cannot give or ask for approval; Kami shows its own card when a change needs one.",
		Parameters: cards.Parameters(),
	}
}

func serviceIDs() []string {
	ids := make([]string, len(accounts.Catalog))
	for i, service := range accounts.Catalog {
		ids[i] = service.ID
	}
	return ids
}

func (ShowCard) Validate(raw json.RawMessage) error {
	_, err := cards.New(raw)
	return err
}

func (t ShowCard) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	text, _, err := t.ExecutePresented(ctx, raw)
	return text, err
}

func (t ShowCard) ExecutePresented(_ context.Context, raw json.RawMessage) (string, json.RawMessage, error) {
	if t.Delegated {
		return "", nil, errors.New("only the Agent that talks to the user can show a card; put this in your report")
	}
	card, err := cards.New(raw)
	if err != nil {
		return "", nil, err
	}
	switch card["component"] {
	case "Schedule":
		if _, err := t.Tasks.ViewTask(card["scheduleId"].(string)); errors.Is(err, schedule.ErrNotFound) {
			return "", nil, errors.New("there is no scheduled task with this ID; find it with schedule_list")
		} else if err != nil {
			return "", nil, err
		}
	case "Connect":
		if _, ok := accounts.Find(card["service"].(string)); !ok {
			return "", nil, fmt.Errorf("unknown service; use one of %s", strings.Join(serviceIDs(), ", "))
		}
	}
	meta, err := json.Marshal(map[string]any{"card": card})
	return "The card is in the chat.", meta, err
}
