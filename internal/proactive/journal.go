package proactive

import (
	"encoding/json"
	"time"

	sessionformat "kami/harness/session"
)

// legacyResultProjection reads only the pre-upgrade structured result contract.
// It folds existing v4 facts only. An assistant's advertised
// arguments, an unsuccessful tool/result, or an interrupted turn is not a
// completed proactive decision. No extra result or notification log is needed.
type legacyResultProjection struct {
	turn      uint64
	candidate *LegacyResult
	intents   map[string]LegacyResult
	results   []Completed
}

func newLegacyResultProjection() legacyResultProjection {
	return legacyResultProjection{intents: make(map[string]LegacyResult)}
}
func nextLegacyResult(state legacyResultProjection, event sessionformat.Event) (legacyResultProjection, error) {
	switch event.Type {
	case "turn/start":
		var data struct{ Turn uint64 }
		if json.Unmarshal(event.Data, &data) == nil {
			state.turn = data.Turn
		}
		state.candidate = nil
		clear(state.intents)
	case "tool/call":
		var data struct {
			Turn      uint64 `json:"turn"`
			CallID    string `json:"callId"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}
		if json.Unmarshal(event.Data, &data) != nil || state.turn == 0 || data.Turn != state.turn || data.Name != "structured_output" {
			return state, nil
		}
		if result, err := DecodeLegacyResult(json.RawMessage(data.Arguments), time.UnixMilli(event.Time)); err == nil {
			state.intents[data.CallID] = result
		}
	case "tool/result":
		var data struct {
			Turn    uint64 `json:"turn"`
			Message struct {
				CallID  string `json:"toolCallId"`
				IsError bool   `json:"isError"`
			} `json:"message"`
		}
		if json.Unmarshal(event.Data, &data) != nil || data.Turn != state.turn || state.turn == 0 {
			return state, nil
		}
		if result, ok := state.intents[data.Message.CallID]; ok && !data.Message.IsError {
			copy := result
			state.candidate = &copy
		}
		delete(state.intents, data.Message.CallID)
	case "turn/end":
		var data struct {
			Turn   uint64                `json:"turn"`
			Reason struct{ Kind string } `json:"reason"`
		}
		if json.Unmarshal(event.Data, &data) == nil && data.Turn == state.turn && state.turn != 0 && data.Reason.Kind == "completed" && state.candidate != nil {
			state.results = append(state.results, Completed{Turn: state.turn, CompletedAt: event.Time, LegacyResult: *state.candidate})
		}
		state.turn, state.candidate = 0, nil
		clear(state.intents)
	}
	return state, nil
}
func CommittedLegacyResults(events []sessionformat.Event) []Completed {
	state := newLegacyResultProjection()
	for _, event := range events {
		state, _ = nextLegacyResult(state, event)
	}
	return state.results
}

var legacyResultDefinition = sessionformat.ProjectionDefinition[legacyResultProjection]{Key: "proactiveResults", Version: 1, Init: func(sessionformat.Header, uint64) legacyResultProjection { return newLegacyResultProjection() }, Apply: nextLegacyResult}

func SessionLegacyResult(s *sessionformat.LiveSession, turn uint64) (Completed, bool, error) {
	h, err := sessionformat.RegisterProjection(s, &legacyResultDefinition)
	if err != nil {
		return Completed{}, false, err
	}
	type selected struct {
		value Completed
		found bool
	}
	value, err := sessionformat.ReadProjection(h, sessionformat.DurableCut, func(state legacyResultProjection) selected {
		for i := len(state.results) - 1; i >= 0; i-- {
			result := state.results[i]
			if turn == 0 || result.Turn == turn {
				if result.LegacyResult.Notify != nil {
					notify := *result.LegacyResult.Notify
					notify.Evidence = make([]LegacyEvidence, len(result.LegacyResult.Notify.Evidence))
					copy(notify.Evidence, result.LegacyResult.Notify.Evidence)
					result.LegacyResult.Notify = &notify
				}
				return selected{result, true}
			}
		}
		return selected{}
	})
	return value.value, value.found, err
}

// CompletedTurns includes ordinary completions as well as pre-migration results.
// It reads only durable journal events and never interprets final prose as actions.
func CompletedTurns(events []sessionformat.Event) []Completed {
	legacy := map[uint64]Completed{}
	for _, item := range CommittedLegacyResults(events) {
		legacy[item.Turn] = item
	}
	var completed []Completed
	for _, event := range events {
		if event.Type != "turn/end" {
			continue
		}
		var end struct {
			Turn   uint64
			Reason struct{ Kind string }
		}
		if json.Unmarshal(event.Data, &end) != nil || end.Turn == 0 || end.Reason.Kind != "completed" {
			continue
		}
		item := Completed{Turn: end.Turn, CompletedAt: event.Time}
		if old, ok := legacy[end.Turn]; ok {
			item = old
		}
		completed = append(completed, item)
	}
	return completed
}
