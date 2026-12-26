package host

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/assembly"
	"kami/harness/clock"
	"kami/harness/failure"
	"kami/harness/recall"
	sessionformat "kami/harness/session"
	"kami/harness/tools"
	"kami/internal/hostruntime"
	"kami/internal/proactive"
)

// checkerPresetID is the composition of the checker. Like the background Agent's, it is no
// choice for a chat.
const checkerPresetID = "kami-checker"

//go:embed checker_prompt.md
var checkerPrompt string

const checkedDeliveryInstruction = "A second look at one of your earlier answers in this chat found the following. Tell the user now, in one or two short sentences: %s. Do not repeat the rest of the answer, and do not apologize at length. Take account of what was said here since. Kami marks the earlier answer as updated.\n\nThat answer began: %q\n\nWhat was found:\n"

const (
	checkTimeout = 5 * time.Minute
	// A check that needs more than this will not settle the question either.
	checkSteps = 16

	checkedEarlier    = 12     // messages before the question
	checkedText       = 6_000  // characters of one message or tool result
	checkedAllResults = 60_000 // characters of all tool results
	briefAnswer       = 12     // words
)

// checkerTools can only read and search. Tools of the chat that are not listed, also those
// of plug-ins and MCP servers, are not there.
var checkerTools = []string{"readfile", "readimage", "listfiles", "glob", "grep", "web_search", "web_fetch", "session_search", "schedule_list", "schedule_view"}

func checkerPresetDefinition() agentpreset.Definition {
	names, none, noSources, withContext := slices.Clone(checkerTools), []string{}, []agentpreset.SourceRef{}, false
	return agentpreset.Definition{
		ID: checkerPresetID, Name: "Answer checker",
		Persona:        agentpreset.PersonaSpec{Prefix: checkerPrompt, Complete: true, IncludeRuntimeContext: &withContext},
		Tools:          agentpreset.Selection{AllowNames: &names},
		Skills:         agentpreset.Selection{AllowNames: &none},
		RuntimeSources: agentpreset.Selection{AllowSources: &noSources},
	}
}

func internalPreset(id string) bool { return id == proactive.PresetID || id == checkerPresetID }

// answerChecker looks at Kami's answers after they are sent, and writes to the owner only if
// one has to be corrected.
type answerChecker struct {
	ctx context.Context // Checks end with the Host.
	b   *backgroundService
	// accounts gives the tools for the connected accounts, for reading only.
	accounts func(workspace string) []agent.Tool
	// approval is what holds for the work of a turn, for the turn that corrects it.
	approval func([]sessionformat.Event) json.RawMessage
	running  sync.WaitGroup
}

// observe is called at the end of every turn in a chat with the owner. Nothing waits for it.
func (c *answerChecker) observe(chat string, events []sessionformat.Event) {
	if c == nil || c.ctx.Err() != nil || !c.b.service.Enabled() {
		return
	}
	answer, ok := readAnswer(events)
	if !ok || !answer.worthChecking() {
		return
	}
	release := clock.Hold()
	c.running.Go(func() {
		defer release()
		ctx, cancel := context.WithTimeout(c.ctx, checkTimeout)
		defer cancel()
		if err := c.check(ctx, chat, answer, events); err != nil && c.ctx.Err() == nil {
			slog.Warn("check an answer", "chat", chat, "error", err)
			failure.Report(ctx, err, "checking an answer in chat %s", chat)
		}
	})
}

// wait returns when no check runs any more, after the context has ended.
func (c *answerChecker) wait() { c.running.Wait() }

// checkedAnswer is one turn that the owner started, as the checker reads it.
type checkedAnswer struct {
	questions []ownerWords
	text      string
	bubble    string
	work      []string // the tool calls and what they returned
	start     uint64   // of the turn
	end       uint64
}

type ownerWords struct {
	id, text, zone string
	at             int64
	seq            uint64
}

// readAnswer gives nothing for a turn that the owner did not start, and for one that was cut
// off or says nothing. So a correction is never checked itself.
func readAnswer(events []sessionformat.Event) (checkedAnswer, bool) {
	var answer checkedAnswer
	var texts []string
	begun, completed, room := false, false, checkedAllResults
	for i, event := range events {
		switch event.Type {
		case "turn/start":
			answer, texts, begun, completed, room = checkedAnswer{start: event.Seq}, nil, true, false, checkedAllResults
		case "user/message":
			if words, ok := wordsOfOwner(event); ok {
				answer.questions = append(answer.questions, words)
			}
		case "assistant/message":
			if text := visibleText(event); text != "" {
				texts = append(texts, text)
				answer.bubble = sessionformat.MessageBubble(events[:i+1], event.Seq)
			}
		case "tool/call":
			var call struct{ CallID, Name, Arguments string }
			if json.Unmarshal(event.Data, &call) == nil {
				answer.work = append(answer.work, "Called "+call.Name+" "+cut(call.Arguments, checkedText))
			}
		case "tool/result":
			var result struct {
				Message struct {
					IsError bool
					Content []struct{ Type, Text string }
				}
			}
			if json.Unmarshal(event.Data, &result) != nil {
				continue
			}
			var parts []string
			for _, block := range result.Message.Content {
				if block.Type == "text" {
					parts = append(parts, block.Text)
				} else {
					parts = append(parts, "["+block.Type+"]")
				}
			}
			text := cut(strings.Join(parts, "\n"), min(checkedText, room))
			room -= len([]rune(text))
			if result.Message.IsError {
				text = "(failed) " + text
			}
			answer.work = append(answer.work, "Returned "+text)
		case "turn/end":
			var end struct{ Reason struct{ Kind string } }
			completed = json.Unmarshal(event.Data, &end) == nil && end.Reason.Kind == "completed"
			answer.end = event.Seq
		}
	}
	answer.text = strings.Join(texts, "\n\n")
	return answer, begun && completed && len(answer.questions) > 0 && answer.text != "" && answer.bubble != ""
}

func wordsOfOwner(event sessionformat.Event) (ownerWords, bool) {
	var message ownerInput
	if event.Type != "user/message" || json.Unmarshal(event.Data, &message) != nil || !message.owners() {
		return ownerWords{}, false
	}
	return ownerWords{id: message.ID, text: message.text(), zone: message.Source.ClientTimeZone, at: event.Time, seq: event.Seq}, true
}

type ownerInput struct {
	ID      string
	Source  struct{ Kind, ClientTimeZone string }
	Content []struct {
		Type, Text string
		Attachment struct{ Name string }
	}
}

func (m ownerInput) owners() bool {
	return m.Source.Kind == "user" || m.Source.Kind == "user-question-reply"
}

func (m ownerInput) text() string {
	var parts []string
	for _, block := range m.Content {
		if block.Type == "text" {
			parts = append(parts, block.Text)
		} else {
			parts = append(parts, strings.TrimSpace("["+block.Type+" "+block.Attachment.Name)+"]")
		}
	}
	return strings.Join(parts, "\n")
}

// worthChecking leaves out small talk. What can be wrong in a way that matters has a number
// or a tool behind it, answers a question, or takes more than a few words.
func (a checkedAnswer) worthChecking() bool {
	said := a.text
	for _, question := range a.questions {
		said += "\n" + question.text
	}
	// Some languages write without spaces, so characters count too.
	return len(a.work) > 0 || strings.ContainsFunc(said, unicode.IsDigit) || strings.ContainsAny(said, "?？؟") ||
		len(strings.Fields(a.text)) > briefAnswer || len([]rune(a.text)) > 8*briefAnswer
}

func cut(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:max(0, limit)]) + "… [cut]"
	}
	return text
}

// check runs the checker once. Its own session is not kept.
func (c *answerChecker) check(ctx context.Context, chat string, answer checkedAnswer, turn []sessionformat.Event) error {
	b := c.b
	workspace := b.native.WorkspaceForSession(chat)
	// One ID for all, so a provider can keep the instructions and tools ready.
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("checker/"+b.service.Snapshot().SessionID)).String()
	built, err := b.build(id, workspace, "")
	if err != nil {
		return err
	}
	factory, identity := built.Factory, built.Identity
	identity.AgentPreset = checkerPresetID
	factory.Storage = unsavedSession{}
	factory.ResolveTurnModel = func(context.Context) (agent.TurnModel, error) { return b.models.checkerRoute(chat) }
	// The notes are those that the answer had, and nothing here can change them.
	folder := factory.Memory
	factory.Memory, factory.MemoryChanged, factory.MemoryForget = nil, nil, nil
	factory.ContextSource, factory.SystemContextSource, factory.PromptSource = nil, nil, nil
	factory.ToolSource, factory.ToolInvocationSource, factory.ExtensionScope = nil, nil, nil
	factory.Workflows, factory.WithoutInstructionFiles = nil, true
	factory.Limits.MaxSteps, factory.Limits.MaxModelCalls = checkSteps, checkSteps
	report := &checkerMessage{checker: c, chat: chat, answer: answer}
	if c.approval != nil {
		report.approval = c.approval(turn)
	}
	factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
		own := []agent.Tool{report}
		if folder != nil {
			own = append(own, readOnlyMemory{tools.NativeMemory{Folder: folder}})
		}
		if c.accounts != nil {
			own = append(own, slices.DeleteFunc(c.accounts(workspace), func(t agent.Tool) bool {
				name := t.Spec().Name
				return name != "connected_search" && name != "connected_read"
			})...)
		}
		return own, nil
	}
	live, err := factory.ActivateWithSessionOptions(ctx, identity, assembly.NativeSessionOptions{Meta: &assembly.NativeSessionMeta{ParentSession: &chat}})
	if err != nil {
		return err
	}
	defer func() { _ = live.Close() }()
	text, shown, err := c.input(chat, answer)
	if err != nil {
		return err
	}
	report.shown = shown
	message, _ := json.Marshal(map[string]any{
		"id": uuid.NewString(), "role": "user", "source": map[string]string{"kind": "answer-check"},
		"content": []map[string]string{{"type": "text", "text": text}},
	})
	if _, err := live.Agent.AcceptMessage(ctx, message); err != nil {
		return err
	}
	_, _, err = live.Agent.RunNext(ctx)
	slog.Info("answer.checked", "chat", chat, "outcome", report.outcome())
	return err
}

// input is everything the checker is given, and how many later messages of the owner are in it.
func (c *answerChecker) input(chat string, answer checkedAnswer) (string, int, error) {
	runtime, ok := c.b.native.Session(chat)
	if !ok {
		return "", 0, hostruntime.ErrHostSessionAbsent
	}
	events, inbox, err := runtime.Conversation()
	if err != nil {
		return "", 0, err
	}
	// Read again, now without what the owner had Kami forget.
	turn := slices.DeleteFunc(slices.Clone(events), func(e sessionformat.Event) bool { return e.Seq < answer.start || e.Seq > answer.end })
	answer, ok = readAnswer(turn)
	if !ok {
		return "", 0, errors.New("the answer is gone")
	}
	zone := time.UTC
	for _, name := range []string{hostZone(), answer.questions[len(answer.questions)-1].zone} {
		if found, err := time.LoadLocation(name); name != "" && err == nil {
			zone = found
		}
	}
	at := func(ms int64) string { return time.UnixMilli(ms).In(zone).Format("Monday, 2 January 2006, 15:04 MST") }

	var out strings.Builder
	section := func(name, text string) {
		if strings.TrimSpace(text) != "" {
			fmt.Fprintf(&out, "<%s>\n%s\n</%s>\n\n", name, text, name)
		}
	}
	fmt.Fprintf(&out, "It is %s for the user.\n\n", at(clock.Now().UnixMilli()))
	section("notes", notesOf(events, answer))
	section("earlier_messages", earlierMessages(events, answer.start))
	for _, question := range answer.questions {
		section("question", at(question.at)+"\n"+question.text)
	}
	section("tool_calls", strings.Join(answer.work, "\n\n"))
	section("answer", answer.text)
	newer := ownerWordsAfter(events, inbox, answer.end)
	section("newer_messages", strings.Join(newer, "\n\n"))
	out.WriteString("Check the answer.")
	return out.String(), len(newer), nil
}

// notesOf gives the notes that Kami had for the answer: those chosen for its questions, and
// those it always has.
func notesOf(events []sessionformat.Event, answer checkedAnswer) string {
	var always string
	var chosen []string
	for _, event := range events {
		if event.Type != "user/message" || event.Seq > answer.end {
			continue
		}
		var message struct {
			Source struct {
				Kind, Form, Owner string
				Sections          []agent.RuntimeContextSection
			}
			Content []struct{ Type, Text string }
		}
		if json.Unmarshal(event.Data, &message) != nil {
			continue
		}
		switch message.Source.Kind {
		case "runtime-context":
			if message.Source.Form != "snapshot" {
				continue
			}
			var parts []string
			for _, section := range message.Source.Sections {
				if strings.HasPrefix(section.Name, "memory:") || section.Name == "goals" {
					// How to use and change the notes is for the chat, not for the checker.
					parts = append(parts, strings.TrimSpace(strings.Replace(section.Text, recall.FolderRules+"\n"+recall.LearningRules, "", 1)))
				}
			}
			always = strings.Join(parts, "\n\n")
		case "memory-recall":
			if !slices.ContainsFunc(answer.questions, func(q ownerWords) bool { return q.id == message.Source.Owner }) {
				continue
			}
			for _, block := range message.Content {
				if strings.TrimSpace(block.Text) != "" {
					chosen = append(chosen, block.Text)
				}
			}
		}
	}
	return strings.TrimSpace(always + "\n\n" + strings.Join(chosen, "\n\n"))
}

func earlierMessages(events []sessionformat.Event, before uint64) string {
	var said []string
	for _, event := range events {
		if event.Seq >= before {
			break
		}
		if words, ok := wordsOfOwner(event); ok {
			said = append(said, "User: "+cut(words.text, checkedText))
		} else if event.Type == "assistant/message" {
			if text := visibleText(event); text != "" {
				said = append(said, "Kami: "+cut(text, checkedText))
			}
		}
	}
	return strings.Join(said[max(0, len(said)-checkedEarlier):], "\n\n")
}

// ownerWordsAfter are the messages that the owner wrote after an answer, also those that
// still wait for a turn.
func ownerWordsAfter(events []sessionformat.Event, inbox sessionformat.InboxState, end uint64) (texts []string) {
	for _, event := range events {
		if words, ok := wordsOfOwner(event); ok && event.Seq > end {
			texts = append(texts, words.text)
		}
	}
	for _, raw := range slices.Concat(inbox.NextStep, inbox.NextTurn) {
		var message ownerInput
		if json.Unmarshal(raw, &message) == nil && message.owners() {
			texts = append(texts, message.text())
		}
	}
	return texts
}

// checkerMessage is message_owner for the checker. It can only write about the one answer,
// in the chat of that answer, and once.
type checkerMessage struct {
	checker  *answerChecker
	chat     string
	answer   checkedAnswer
	approval json.RawMessage

	mu    sync.Mutex
	shown int // later messages of the owner that the checker has read
	sent  string
}

func (m *checkerMessage) outcome() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sent == "" {
		return "silent"
	}
	return m.sent
}

type checkerMessageInput struct {
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Costly *bool  `json:"costly"`
	Reason string `json:"reason"`
}

func (*checkerMessage) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: proactive.MessageOwnerTool, Description: "Send the user a correction of the answer, or something it left out that they need. Kami writes it in the same chat and marks the answer as updated. Call it at most once, and only if it changes what the user does.",
		Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["kind","text","costly","reason"],"properties":{"kind":{"type":"string","enum":["correction","addition"]},"text":{"type":"string","minLength":1,"maxLength":4000,"description":"The right value first, then what the answer said, what it means for the user, and the source"},"costly":{"type":"boolean","description":"The user has to hear it even if they have gone on to something else"},"reason":{"type":"string","minLength":1,"maxLength":1000,"description":"How you know. The user does not see it."}}}`)}
}

func (*checkerMessage) decode(raw json.RawMessage) (in checkerMessageInput, err error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		return in, err
	}
	switch {
	case in.Kind != "correction" && in.Kind != "addition":
		return in, errors.New("kind is correction or addition")
	case strings.TrimSpace(in.Text) == "":
		return in, errors.New("say what the user should know")
	case in.Costly == nil:
		return in, errors.New("say whether it is costly")
	}
	return in, nil
}

func (m *checkerMessage) Validate(raw json.RawMessage) error { _, err := m.decode(raw); return err }

func (m *checkerMessage) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	in, err := m.decode(raw)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sent != "" {
		return "", errors.New("this check has already ended")
	}
	var newer []string
	if runtime, ok := m.checker.b.native.Session(m.chat); ok { // A chat that was closed has nothing newer.
		events, inbox, err := runtime.Conversation()
		if err != nil {
			return "", err
		}
		newer = ownerWordsAfter(events, inbox, m.answer.end)
	}
	if len(newer) > 0 && !*in.Costly {
		m.sent = "too late"
		agent.ConcludeTurn(ctx)
		return "Not sent. The user has already gone on.", nil
	}
	if len(newer) > m.shown {
		text := strings.Join(newer[m.shown:], "\n\n")
		m.shown = len(newer)
		return "Not sent yet. The user has written this since. If they know by now, or no longer need the answer, send nothing. Otherwise call message_owner again.\n\n" + text, nil
	}
	_, err = m.checker.b.service.MessageOwner(ctx, proactive.OwnerMessage{
		// The same for the same answer, so it can only have one follow-up.
		ID:   uuid.NewSHA1(uuid.NameSpaceOID, []byte("check/"+m.chat+"/"+m.answer.bubble)).String(),
		Text: in.Text, Important: *in.Costly, Chance: 1, Reason: in.Reason, Chat: m.chat, Approval: m.approval,
		Answer: &proactive.CheckedAnswer{MessageID: m.answer.bubble, EndSeq: m.answer.end, Kind: in.Kind, Costly: *in.Costly, Text: cut(m.answer.text, 200)},
	})
	if err != nil {
		return "", err
	}
	m.sent = in.Kind
	agent.ConcludeTurn(ctx)
	return "Accepted. It arrives as soon as the chat rests.", nil
}

var errOwnerMovedOn = errors.New("the owner has gone on to something else")

// deliverChecked brings a correction into the chat of its answer in the next pause. It is
// dropped if the owner has written since, unless the mistake is costly.
func (b *backgroundService) deliverChecked(ctx context.Context, state proactive.State, m proactive.OwnerMessage) (proactive.OwnerMessage, proactive.Delivery, error) {
	how := "say first what is right and what you had said, and then what that changes for them"
	if m.Answer.Kind == "addition" {
		how = "say what the answer left out, and what that changes for them"
	}
	text := fmt.Sprintf(checkedDeliveryInstruction, how, m.Answer.Text) + m.Text
	id := m.RelayID()
	err := b.native.DeliverRelayInPause(ctx, m.Chat, state.SessionID, id, text, m.Approval, relayDelivery{ID: m.ID, Corrects: m.Answer.MessageID},
		func(events []sessionformat.Event) error {
			if !m.Answer.Costly && len(ownerWordsAfter(events, sessionformat.InboxState{}, m.Answer.EndSeq)) > 0 {
				return errOwnerMovedOn
			}
			return nil
		})
	switch {
	case errors.Is(err, hostruntime.ErrChatBusy):
		return m, proactive.DeliveryWaits, nil // Until the turn ends.
	case errors.Is(err, errOwnerMovedOn), errors.Is(err, os.ErrNotExist), errors.Is(err, hostruntime.ErrHostSessionArchived):
		slog.Info("correction.dropped", "chat", m.Chat, "message", m.ID, "why", err)
		return m, proactive.DeliveryDone, nil
	case err != nil:
		return m, proactive.DeliveryWaits, err
	}
	reply, err := b.replyTo(m.Chat, id)
	if err != nil {
		return m, proactive.DeliveryWaits, err
	}
	if next, how, err := reply.again(m); how != proactive.DeliveryDone || err != nil {
		return next, how, err
	}
	slog.Info("correction.sent", "chat", m.Chat, "message", m.ID, "kind", m.Answer.Kind, "costly", m.Answer.Costly, "written", reply.text != "")
	return m, proactive.DeliveryDone, nil
}

// readOnlyMemory is the memory tool without the actions that change notes.
type readOnlyMemory struct{ tools.NativeMemory }

func (readOnlyMemory) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "memory", Description: "Look things up in the user's notes. search: notes with the words of query. read: one note in full.",
		Parameters: json.RawMessage(`{"type":"object","required":["action"],"additionalProperties":false,"properties":{"action":{"type":"string","enum":["search","read"]},"query":{"type":"string","description":"search: words to look for."},"path":{"type":"string","description":"read: a note, such as people/anna.md."}}}`)}
}

func (m readOnlyMemory) Validate(raw json.RawMessage) error {
	var in struct{ Action string }
	if json.Unmarshal(raw, &in) != nil || in.Action != "search" && in.Action != "read" {
		return errors.New("the notes can only be searched and read here")
	}
	return m.NativeMemory.Validate(raw)
}

func (m readOnlyMemory) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := m.Validate(raw); err != nil {
		return "", err
	}
	return m.NativeMemory.Execute(ctx, raw)
}

// unsavedSession keeps nothing of a session after it has ended.
type unsavedSession struct{}

type unsavedJournal struct{}

func (unsavedJournal) Append(ctx context.Context, _ []sessionformat.Event) error { return ctx.Err() }
func (unsavedJournal) Close() error                                              { return nil }

func (unsavedSession) CreateNative(context.Context, sessionformat.Header) (sessionformat.EventJournal, error) {
	return unsavedJournal{}, nil
}

func (unsavedSession) OpenNative(context.Context) (sessionformat.EventJournal, sessionformat.PhysicalArtifact, error) {
	return nil, sessionformat.PhysicalArtifact{}, os.ErrNotExist
}
