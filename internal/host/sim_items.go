//go:build sim

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"kami/harness/assembly"
	"kami/harness/clock"
	sessionformat "kami/harness/session"
	"kami/internal/connectors"
	"kami/internal/durablefs"
	"kami/thirdparty/accounts"
)

// simItems is what the owner's mail and calendar gain.
type simItems struct {
	Account  string     `json:"account"` // the owner's address
	Mail     []simMail  `json:"mail"`
	Calendar []simEvent `json:"calendar"`
}

type simMail struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	Subject string    `json:"subject"`
	Text    string    `json:"text"`
}

// simEvent starts and ends at a date for whole days, otherwise at a time.
type simEvent struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Starts   string   `json:"starts"`
	Ends     string   `json:"ends"`
	Location string   `json:"location"`
	With     []string `json:"with"`
	Text     string   `json:"text"`
}

// account words the items as thirdparty/accounts/google.go does, so that Kami
// reads the same text as after a real sync.
func (in simItems) account() connectors.SimulatedAccount {
	out := connectors.SimulatedAccount{Owner: in.Account}
	for _, m := range in.Mail {
		out.Mail = append(out.Mail, accounts.Item{ID: m.ID, Version: m.ID, Title: m.Subject, URL: "https://mail.google.com/mail/#all/" + m.ID, Author: m.From, At: m.At, Text: "To: " + m.To + "\n\n" + m.Text})
	}
	for _, e := range in.Calendar {
		starts, day := simItemTime(e.Starts)
		ends, lastDay := simItemTime(e.Ends)
		if lastDay {
			ends = ends.AddDate(0, 0, 1)
		}
		text := "Calendar: " + in.Account + "\nWhen: " + e.Starts + " to " + e.Ends + "\nWhere: " + e.Location + "\nWith: " + strings.Join(e.With, ", ") + "\n\n" + e.Text
		out.Calendar = append(out.Calendar, accounts.Item{ID: in.Account + "/" + e.ID, Title: e.Title, Author: in.Account, At: starts, Ends: ends, WholeDay: day, Text: text})
	}
	return out
}

// simItemTime reads a time or a date, and is zero for anything else.
func simItemTime(text string) (at time.Time, day bool) {
	if at, err := time.Parse(time.RFC3339, text); err == nil {
		return at, false
	}
	at, err := time.Parse(time.DateOnly, text)
	return at, err == nil
}

var errChatExists = errors.New("this chat exists already")

// simChat is a conversation that is written instead of held.
type simChat struct {
	ID       string       `json:"id"`   // chosen by the Host if empty
	Main     bool         `json:"main"` // the one chat that every account has
	Title    string       `json:"title"`
	Messages []simMessage `json:"messages"`
}

type simMessage struct {
	From string    `json:"from"` // owner or kami
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

func (in simChat) write(ctx context.Context, host driven) error {
	if _, err := findHostSession(ctx, host.root, in.ID); err == nil {
		return errChatExists
	}
	if len(in.Messages) == 0 {
		return errors.New("it has no messages")
	}
	previous := in.Messages[0].At
	for i, m := range in.Messages {
		if m.From != "owner" && m.From != "kami" || strings.TrimSpace(m.Text) == "" {
			return fmt.Errorf("message %d needs a text from owner or kami", i+1)
		}
		if m.At.IsZero() || m.At.Before(previous) || m.At.After(clock.Now()) {
			return fmt.Errorf("message %d is out of order or later than now", i+1)
		}
		previous = m.At
	}
	// Before anything is stored: a chat needs a model to go on with.
	if !in.Main {
		if err := host.models.reserve(in.ID); err != nil {
			return err
		}
	}
	workspace := defaultSessionWorkspace(host.root, in.ID)
	if err := durablefs.EnsureDirectory(workspace); err != nil {
		return err
	}
	preset, err := host.engines.presets.Resolve(ctx, "")
	if err != nil {
		return err
	}
	journal := &simJournal{model: host.models.defaultModel()}
	journal.conversation(in)
	if journal.err != nil {
		return journal.err
	}
	header := sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: in.ID, CreatedAt: in.Messages[0].At.UnixMilli(), CWD: workspace, AgentPreset: preset.ID()}
	prepared, err := sessionformat.PrepareSession(header, journal.events, nil)
	if err != nil {
		return err
	}
	written, err := host.atWorkspace(workspace).CreatePrepared(ctx, prepared.Header(), prepared.Events())
	if err != nil {
		return err
	}
	if err := written.Close(); err != nil || !in.Main {
		return err
	}
	return host.native.EnsureMainSession(ctx, in.ID, "")
}

// simJournal collects the events that a held conversation leaves behind.
type simJournal struct {
	model  string
	at     time.Time
	turn   uint64
	events []sessionformat.Event
	err    error
}

func (j *simJournal) add(kind string, data any, surface string) uint64 {
	raw, err := json.Marshal(data)
	j.err = errors.Join(j.err, err)
	seq := uint64(len(j.events))
	event := sessionformat.Event{Type: kind, Seq: seq, Time: j.at.UnixMilli(), Data: raw}
	if surface != "" {
		event.SurfaceOp = json.RawMessage(surface)
	}
	j.events = append(j.events, event)
	return seq
}

func simText(role string, source any, text string) map[string]any {
	return map[string]any{"id": uuid.NewString(), "role": role, "source": source, "content": []map[string]string{{"type": "text", "text": text}}}
}

func (j *simJournal) conversation(in simChat) {
	const show = `"append"`
	j.at = in.Messages[0].At
	j.add("system/message", map[string]any{"message": simText("system", map[string]string{"kind": "kami/initial-system"}, assembly.DefaultCoreSystemPrompt)}, show)
	open, answered := false, false
	position := map[string]any{}
	begin := func() {
		if !open {
			j.turn++
			open, position = true, map[string]any{"turn": j.turn, "step": 1}
			j.add("turn/start", map[string]any{"turn": j.turn}, "")
			j.add("step/start", position, "")
		}
	}
	end := func() {
		if open {
			j.add("step/end", position, "")
			j.add("turn/end", map[string]any{"turn": j.turn, "reason": map[string]string{"kind": "completed"}}, "")
		}
		open, answered = false, false
	}
	for _, m := range in.Messages {
		if answered { // Also between two messages of Kami's: the second came on its own.
			end()
		}
		j.at = m.At
		begin()
		if m.From == "owner" {
			j.add("user/message", simText("user", map[string]string{"kind": "user"}, m.Text), show)
			continue
		}
		j.add("assistant/message", map[string]any{"turn": j.turn, "step": 1, "stream": []any{},
			"message": simText("assistant", map[string]string{"kind": "model", "provider": "simulated", "model": j.model}, m.Text)}, show)
		answered = true
	}
	end()
	if in.Title != "" {
		j.add("session/title", sessionformat.SessionTitle{Title: in.Title, MessageSeqs: []uint64{}, Source: sessionformat.TitleSource{Kind: "user"}}, "")
	}
}
