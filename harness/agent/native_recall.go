package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/harness/recall"
	sessionformat "kami/harness/session"
)

// SetRecall chooses once per incoming message; model steps and compaction reuse it.
func (a *NativeLoop) SetRecall(source func(context.Context, recall.Turn) (recall.Result, error), root, cwd string) {
	a.recallSource = source
	a.memoryRoot = root
	a.memoryCWD = cwd
}

func (a *NativeLoop) prepareRecall(ctx context.Context, raw json.RawMessage) error {
	if a.recallSource == nil {
		return nil
	}
	raw = a.session.ModelMessage(raw)
	var incoming struct {
		ID     string
		Source struct {
			Kind, ClientTimeZone string
			Topics               []string
		}
		Content []struct{ Type, Text string }
	}
	if err := json.Unmarshal(raw, &incoming); err != nil {
		return err
	}
	if !recallStartsMessage(incoming.Source.Kind) {
		return nil
	}
	events := a.session.ModelEvents()
	background := !recallOwnerMessage(incoming.Source.Kind)
	if _, started := recallOwner(events); background && started {
		return nil // News that arrives during a turn leaves the notes of its message in place.
	}
	turn := recall.Turn{Message: recallText(incoming.Content), MessageTopics: incoming.Source.Topics, Background: background}
	zone := incoming.Source.ClientTimeZone
	var starts []int // where each of the owner's messages is in Recent
	for _, event := range events {
		switch event.Type {
		case "user/message":
			var m struct {
				Source struct {
					Kind, ClientTimeZone string
					Topics               []string
				}
				Content []struct{ Type, Text string }
			}
			if json.Unmarshal(event.Data, &m) != nil || !recallOwnerMessage(m.Source.Kind) {
				continue
			}
			if incoming.Source.ClientTimeZone == "" && m.Source.ClientTimeZone != "" {
				zone = m.Source.ClientTimeZone
			}
			text := recallText(m.Content)
			turn.History = append(turn.History, text)
			turn.HistoryTopics = append(turn.HistoryTopics, m.Source.Topics)
			starts = append(starts, len(turn.Recent))
			turn.Recent = append(turn.Recent, "Owner: "+text)
		case "assistant/message":
			var m struct {
				Message struct{ Content []struct{ Type, Text string } }
			}
			if json.Unmarshal(event.Data, &m) == nil && strings.TrimSpace(recallText(m.Message.Content)) != "" {
				turn.Recent = append(turn.Recent, "Kami: "+recallText(m.Message.Content))
			}
		}
	}
	if len(turn.History) > 5 {
		turn.Recent = turn.Recent[starts[len(starts)-5]:]
		turn.HistoryTopics = turn.HistoryTopics[len(turn.History)-5:]
		turn.History = turn.History[len(turn.History)-5:]
	}
	turn.Now = clock.Now().UTC()
	if location, err := time.LoadLocation(zone); err == nil {
		turn.Now = turn.Now.In(location)
	}
	result, err := a.recallSource(ctx, turn)
	if err != nil {
		return err
	}
	slog.Info("memory.recall.completed", "session", a.session.Header().ID, "owner", incoming.ID, "policy", result.Policy, "notes", result.Notes)
	record, _ := json.Marshal(result)
	message := nativeTextMessage(uuid.NewString(), "user", map[string]any{"kind": "memory-recall", "owner": incoming.ID, "result": json.RawMessage(record)}, result.Chosen)
	_, err = a.append("user/message", message, json.RawMessage(`"append"`), nil)
	return err
}

// recallModelSurface recovers the latest message's selection from the journal
// when compaction has shadowed it. Summaries still see only the conversation.
func recallModelSurface(surface sessionformat.Surface, events []sessionformat.Event) sessionformat.Surface {
	owner, _ := recallOwner(events)
	recalls := map[string]sessionformat.Event{}
	for _, event := range events {
		if event.Type != "user/message" {
			continue
		}
		var m struct {
			Source struct{ Kind, Owner string }
		}
		if json.Unmarshal(event.Data, &m) != nil {
			continue
		}
		if m.Source.Kind == "memory-recall" && !recallEmpty(event.Data) {
			recalls[m.Source.Owner] = event
		}
	}
	surface = filterRecallSurfaceForOwner(surface, false, owner)
	chosen, ok := recalls[owner]
	if !ok {
		return surface
	}
	insert := len(surface.Messages)
	for i, raw := range surface.Messages {
		var m struct {
			ID     string
			Source struct{ Kind, Owner string }
		}
		_ = json.Unmarshal(raw, &m)
		if m.Source.Kind == "memory-recall" && m.Source.Owner == owner {
			return surface
		}
		if m.ID == owner {
			insert = i
		}
	}
	surface.Messages = append(surface.Messages, nil)
	copy(surface.Messages[insert+1:], surface.Messages[insert:])
	surface.Messages[insert] = chosen.Data
	surface.MessageSeqs = append(surface.MessageSeqs, 0)
	copy(surface.MessageSeqs[insert+1:], surface.MessageSeqs[insert:])
	surface.MessageSeqs[insert] = chosen.Seq
	return surface
}

// filterRecallSurface changes only the request projection; the journal keeps originals.
func filterRecallSurface(surface sessionformat.Surface, summary bool) sessionformat.Surface {
	return filterRecallSurfaceForOwner(surface, summary, "")
}

func filterRecallSurfaceForOwner(surface sessionformat.Surface, summary bool, ownerOverride string) sessionformat.Surface {
	latestOwner := ""
	latestSnapshot := -1
	type metadata struct {
		ID, Role, ToolCallID string
		Source               struct {
			Kind, Owner, Form string
			MemoryRead        bool `json:"memoryRead"`
		}
		Content []struct{ Type, ID, Name, Arguments string }
	}
	decoded := make([]metadata, len(surface.Messages))
	for i, raw := range surface.Messages {
		_ = json.Unmarshal(raw, &decoded[i])
		m := decoded[i]
		if m.Role == "user" && (recallStartsMessage(m.Source.Kind)) {
			latestOwner = m.ID
		}
		if m.Source.Kind == "runtime-context" && m.Source.Form == "snapshot" {
			latestSnapshot = i
		}
	}
	if ownerOverride != "" {
		latestOwner = ownerOverride
	}
	out := surface
	out.Messages = nil
	out.MessageSeqs = nil
	owner := ""
	reads := map[string]string{}
	for i, raw := range surface.Messages {
		m := decoded[i]
		if m.Role == "user" && (recallStartsMessage(m.Source.Kind)) {
			owner = m.ID
		}
		for _, b := range m.Content {
			if b.Type == "tool-call" && (b.Name == "memory" || b.Name == "goals") {
				var args struct{ Action string }
				if json.Unmarshal([]byte(b.Arguments), &args) == nil && (args.Action == "read" || args.Action == "search" || b.Name == "goals" && args.Action == "list") {
					reads[b.ID] = owner
				}
			}
		}
		if m.Source.Kind == "runtime-context" && (summary || i != latestSnapshot) {
			continue
		}
		// A turn without chosen notes has a record, but providers refuse a message without text.
		if m.Source.Kind == "memory-recall" && (summary || m.Source.Owner != latestOwner || recallEmpty(raw)) {
			continue
		}
		readOwner, isRead := reads[m.ToolCallID]
		if m.Source.Kind == "memory-read" || m.Source.MemoryRead {
			readOwner, isRead = m.Source.Owner, true
		}
		if m.Role == "tool" && isRead && (summary || readOwner != latestOwner) {
			var value map[string]any
			_ = json.Unmarshal(raw, &value)
			value["content"] = []any{map[string]any{"type": "text", "text": "Memory read, removed after its turn"}}
			delete(value, "providerReplay")
			raw, _ = json.Marshal(value)
		}
		out.Messages = append(out.Messages, raw)
		out.MessageSeqs = append(out.MessageSeqs, surface.MessageSeqs[i])
	}
	return out
}

func (a *NativeLoop) memoryReadSource(resultName, callID string) map[string]any {
	if a.memoryRoot == "" {
		return nil
	}
	surface, err := a.session.ModelSurface()
	if err != nil {
		return nil
	}
	for _, raw := range surface.Messages {
		var m struct {
			Content []struct{ Type, ID, Name, Arguments string }
		}
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		for _, b := range m.Content {
			if b.Type != "tool-call" || b.ID != callID {
				continue
			}
			var args struct{ Action, Path, Directory string }
			if json.Unmarshal([]byte(b.Arguments), &args) != nil {
				return nil
			}
			read := resultName == "memory" && (args.Action == "read" || args.Action == "search") || resultName == "goals" && args.Action == "list"
			if resultName == "grep" || resultName == "glob" || resultName == "readfile" || resultName == "searchfiles" || resultName == "listfiles" {
				p := args.Path
				if p == "" {
					p = args.Directory
				}
				if !filepath.IsAbs(p) {
					p = filepath.Join(a.memoryCWD, p)
				}
				if resolved, err := filepath.EvalSymlinks(p); err == nil {
					p = resolved
				}
				root := a.memoryRoot
				if resolved, err := filepath.EvalSymlinks(root); err == nil {
					root = resolved
				}
				rel, err := filepath.Rel(root, p)
				read = err == nil && (rel == "." || filepath.IsLocal(rel))
			}
			if read {
				owner, _ := recallOwner(a.session.Events())
				return map[string]any{"kind": "tool", "callId": callID, "memoryRead": true, "owner": owner}
			}
			return nil
		}
	}
	return nil
}

func (a *NativeLoop) RecallHistory() []string { return a.RecallHistoryTurn().History }

// RecallHistoryTurn keeps each message's saved topic bindings beside its text.
func (a *NativeLoop) RecallHistoryTurn() recall.Turn {
	var turn recall.Turn
	for _, event := range a.session.ModelEvents() {
		if event.Type != "user/message" {
			continue
		}
		var message struct {
			Source struct {
				Kind   string
				Topics []string
			}
			Content []struct{ Type, Text string }
		}
		if json.Unmarshal(event.Data, &message) != nil {
			continue
		}
		if recallStartsMessage(message.Source.Kind) {
			turn.Scheduled = ""
			if message.Source.Kind == "schedule" {
				turn.Scheduled = recallText(message.Content)
			}
		}
		if !recallOwnerMessage(message.Source.Kind) {
			continue
		}
		turn.History = append(turn.History, recallText(message.Content))
		turn.HistoryTopics = append(turn.HistoryTopics, message.Source.Topics)
	}
	if len(turn.History) > 6 {
		turn.HistoryTopics = turn.HistoryTopics[len(turn.History)-6:]
		turn.History = turn.History[len(turn.History)-6:]
	}
	return turn
}

func (a *NativeLoop) ScoutRecall(ctx context.Context, input recall.ScoutInput) (recall.Selection, error) {
	route := ModelRoute{Provider: a.provider, Model: a.modelID, ReasoningEffort: "low"}
	ctx = WithModelRoute(ctx, route)
	ctx = WithModelCallOptions(ctx, ModelCallOptions{Purpose: "recall"})
	raw, err := json.Marshal(input)
	if err != nil {
		return recall.Selection{}, err
	}
	response, err := a.model.Complete(WithModelCaller(ctx, a.session.Header()), []Message{{Role: "system", Content: recall.ScoutPrompt}, {Role: "user", Content: string(raw)}}, nil)
	if err != nil {
		return recall.Selection{}, err
	}
	var selection recall.Selection
	// Models often put JSON in a code block, or a sentence before it.
	text := response.Content
	if from, to := strings.Index(text, "{"), strings.LastIndex(text, "}"); from >= 0 && to > from {
		text = text[from : to+1]
	}
	err = json.Unmarshal([]byte(text), &selection)
	return selection, err
}

// recallOwner is the message whose notes are in use: the owner's latest one, or the
// one that started the turn. Started tells whether the current turn has one already.
func recallOwner(events []sessionformat.Event) (owner string, started bool) {
	for _, event := range events {
		if event.Type == "turn/start" {
			started = false
		}
		if event.Type != "user/message" {
			continue
		}
		var m struct {
			ID     string
			Source struct{ Kind string }
		}
		if json.Unmarshal(event.Data, &m) == nil && (recallOwnerMessage(m.Source.Kind) || recallStartsMessage(m.Source.Kind) && !started) {
			owner, started = m.ID, true
		}
	}
	return owner, started
}

func recallText(blocks []struct{ Type, Text string }) string {
	var text []string
	for _, b := range blocks {
		if b.Type == "text" {
			text = append(text, b.Text)
		}
	}
	return strings.Join(text, "\n")
}

func recallEmpty(raw json.RawMessage) bool {
	var m struct {
		Content []struct{ Type, Text string }
	}
	return json.Unmarshal(raw, &m) == nil && strings.TrimSpace(recallText(m.Content)) == ""
}

func recallStartsMessage(kind string) bool {
	return recallOwnerMessage(kind) || kind == "subagent-settled" || kind == "agent" || kind == "agent-message" || kind == "proactive-wake" || kind == "goal" || kind == "schedule" || kind == "tool-jobs"
}

func recallOwnerMessage(kind string) bool { return kind == "user" || kind == "user-question-reply" }
