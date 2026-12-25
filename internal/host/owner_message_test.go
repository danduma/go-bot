package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
	"kami/internal/proactive"
	"kami/internal/topics"
)

func ownerMessage(text string, more map[string]any) map[string]any {
	call := map[string]any{"text": text, "important": true, "chance": 0.9, "reason": "They asked for it."}
	maps.Copy(call, more)
	return call
}

// messageDesk is a newsDesk whose chats do at the end of a turn what they do in the Host.
type messageDesk struct {
	*newsDesk
	mu      sync.Mutex
	notices []string // the chat and the text of each phone notice
}

func newMessageDesk(t *testing.T) *messageDesk {
	t.Helper()
	d := &messageDesk{newsDesk: newNewsDesk(t)}
	d.b.topics = d.topics
	build := d.native.Build
	d.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err == nil {
			runtime.TurnCommitted = func(events []sessionformat.Event) {
				d.b.observeTurn(events)
				d.b.observeLearningTurn(id, "", events)
				if text := unpromptedReply(events); text != "" {
					d.mu.Lock()
					d.notices = append(d.notices, id+" "+text)
					d.mu.Unlock()
				}
			}
		}
		return runtime, err
	}
	return d
}

func (d *messageDesk) noticed() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.notices)
}

func (d *messageDesk) arrived(t *testing.T) {
	t.Helper()
	eventually(t, "every message has arrived", func() bool { return len(d.b.service.Snapshot().Messages) == 0 })
}

type relayed struct {
	id    string
	seq   uint64
	reply uint64
}

// relays reads from the journal which messages of the background Agent a chat took, and
// the replies to them.
func (d *messageDesk) relays(t *testing.T, chat string) (out []relayed) {
	t.Helper()
	artifact, err := d.native.SessionArtifact(t.Context(), chat)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range artifact.Events {
		var message struct {
			ID     string
			Source struct{ Kind string }
		}
		if event.Type == "user/message" && json.Unmarshal(event.Data, &message) == nil && message.Source.Kind == "agent-message" {
			answer := answerToRelay(artifact.Events, message.ID)
			row := relayed{id: message.ID, seq: event.Seq}
			if answer.text != "" {
				row.reply = answer.seq
			}
			out = append(out, row)
		}
	}
	return out
}

func (d *messageDesk) topic(t *testing.T, slug string) topics.Topic {
	t.Helper()
	topic, err := d.topics.Get(slug)
	if err != nil {
		t.Fatal(err)
	}
	return topic
}

func (d *messageDesk) links(t *testing.T, chat string) map[string]sessionformat.MessageLink {
	t.Helper()
	artifact, err := d.native.SessionArtifact(t.Context(), chat)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := sessionformat.FoldChatMarks(artifact.Events)
	if err != nil {
		t.Fatal(err)
	}
	return marks.Links
}

// The delivery table of the plan: where each message goes, and how often the phone tells.
func TestWhereAMessageToTheOwnerGoes(t *testing.T) {
	for _, test := range []struct {
		name                  string
		more                  map[string]any
		inTopic, inMain, told int
	}{
		{"no topic", nil, 0, 1, 1},
		{"no topic and not important", map[string]any{"important": false}, 0, 1, 1},
		{"routine", map[string]any{"topic": "travel", "important": false}, 1, 0, 0},
		{"important", map[string]any{"topic": "Travel"}, 1, 1, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := newMessageDesk(t)
			travel := d.topic(t, "travel").SessionID
			d.run(t, backgroundCall("message_owner", ownerMessage("Flight KM-41 is cancelled.", test.more)))
			d.arrived(t)
			inTopic, inMain := d.relays(t, travel), d.relays(t, d.main)
			if len(inTopic) != test.inTopic || len(inMain) != test.inMain {
				t.Fatalf("topic %+v, main %+v", inTopic, inMain)
			}
			eventually(t, "the turns are counted", func() bool { return len(d.noticed()) == test.told })
			for _, notice := range d.noticed() {
				if !strings.HasPrefix(notice, d.main) {
					t.Errorf("notice of %s", notice)
				}
			}
			links := d.links(t, d.main)
			if test.inTopic+test.inMain < 2 {
				if len(links) != 0 {
					t.Fatalf("%+v", links)
				}
				return
			}
			if inTopic[0].id != inMain[0].id || len(links) != 1 {
				t.Fatalf("%+v %+v %+v", inTopic, inMain, links)
			}
			for _, link := range links {
				if link.Topic != "travel" || link.Title != "Travel" || link.SessionID != travel || link.Seq != inTopic[0].reply || link.Seq == 0 || link.MessageID == "" {
					t.Fatalf("%+v, the message is %+v", link, inTopic[0])
				}
			}
			rows, err := d.b.learning.List(t.Context(), time.Now())
			if err != nil || len(rows) != 1 || len(rows[0].Sources) != 2 {
				t.Fatalf("one message in two places: %+v %v", rows, err)
			}
		})
	}
}

func TestTheTopicsMessageIsFinishedFirst(t *testing.T) {
	d := newMessageDesk(t)
	d.run(t, backgroundCall("message_owner", ownerMessage("Flight KM-41 is cancelled.", map[string]any{"topic": "travel"})))
	d.arrived(t)
	travel, err := d.native.SessionArtifact(t.Context(), d.topic(t, "travel").SessionID)
	if err != nil {
		t.Fatal(err)
	}
	main, err := d.native.SessionArtifact(t.Context(), d.main)
	if err != nil {
		t.Fatal(err)
	}
	ended, asked := travel.Events[len(travel.Events)-1], main.Events[d.relays(t, d.main)[0].seq]
	if ended.Type != "turn/end" || asked.Time < ended.Time {
		t.Fatalf("the main chat was asked at %d, the topic ended with %s at %d", asked.Time, ended.Type, ended.Time)
	}
}

// A news duty's result is the message that came of it. What the topic's chat then changes
// waits for the owner's button, as the duty wants.
func TestANewsDutysMessageIsItsResultAndKeepsItsApproval(t *testing.T) {
	d := newMessageDesk(t)
	duty := d.news(t, "work", "Tidy up", true)
	change := backgroundCall("connected_api", deleteItem(1))
	d.answer.Store(&change)
	d.run(t, backgroundCall("message_owner", ownerMessage("The list has an old item.", map[string]any{"duty": duty.Path, "important": false})))
	d.arrived(t)

	chat := d.chatOf(t, duty)
	if r := d.waiting(t, 1); r.Chat != chat || r.Duty != duty.Path || !strings.Contains(r.Detail, "tasks/1") {
		t.Fatalf("%+v", r)
	}
	d.made(t)
	list, err := d.duties.List("work")
	if err != nil {
		t.Fatal(err)
	}
	last := list[slices.IndexFunc(list, func(each topics.Duty) bool { return each.Path == duty.Path })].Last
	if in := d.relays(t, chat); last == nil || last.SessionID != chat || last.Text != "Noted." || last.MessageID == "" || len(in) != 1 || last.Seq != in[0].reply {
		t.Fatalf("%+v, %+v", last, in)
	}
	if len(d.relays(t, d.main)) != 0 {
		t.Fatal("a routine result reached the main chat")
	}
	// The outcome of the owner's button is held to the duty as well, and the change is made once.
	r := d.waiting(t, 1)
	if _, err := d.desk.Answer(r.ID, r.Hash, true); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the change is made", func() bool { return len(d.web.made()) == 1 })
	d.made(t, 1)
}

func TestAnUnknownTopicOrDutyIsToldToTheAgent(t *testing.T) {
	for more, want := range map[string]string{"topic": "personal", "duty": "no standing duty"} {
		d := newMessageDesk(t)
		d.run(t, backgroundCall("message_owner", ownerMessage("News.", map[string]any{more: "Nowhere"})))
		events, err := d.b.artifact(t.Context(), d.b.service.Snapshot())
		if err != nil {
			t.Fatal(err)
		}
		if data, _ := json.Marshal(events.Events); !strings.Contains(string(data), want) {
			t.Fatalf("the Agent was not told %q", want)
		}
		if state := d.b.service.Snapshot(); len(state.Messages)+len(state.Sent) != 0 || len(d.relays(t, d.main)) != 0 {
			t.Fatalf("%+v", state)
		}
	}
}

// openTopicDesk starts a Host on root. Its chats and its state are those of the last one.
func openTopicDesk(t *testing.T, root, main, model string) (*messageDesk, topics.Topic) {
	t.Helper()
	f := newBackgroundFixture(t, root, main, model)
	service := topics.New(memory.NewFolder(filepath.Join(root, "memory")), filepath.Join(root, ".dsh", "storages", "topics.json"),
		topicChats{native: f.native, root: root, claim: (&sessionformat.ProcessClaims{}).Acquire})
	if err := service.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.b.topics = service
	d := &messageDesk{newsDesk: &newsDesk{dutyDesk: &dutyDesk{backgroundFixture: f, topics: service}, main: main}}
	return d, d.topic(t, "travel")
}

// turn switches background work on or off as the Controller does, also after each start.
func (d *messageDesk) turn(t *testing.T, on bool) {
	t.Helper()
	body, _ := json.Marshal(backgroundSettings{Enabled: on, MainSessionID: d.main})
	w := httptest.NewRecorder()
	d.b.handler(w, httptest.NewRequestWithContext(t.Context(), http.MethodPut, proactivePath, bytes.NewReader(body)))
	if w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// oneInEach checks that the owner reads one message in the topic, and one in the main chat
// that leads to it.
func (d *messageDesk) oneInEach(t *testing.T, topic string) {
	t.Helper()
	inTopic, inMain, links := d.replies(t, topic), d.replies(t, d.main), d.links(t, d.main)
	if len(inTopic) != 1 || len(inMain) != 1 || len(links) != 1 {
		t.Fatalf("topic %v, main %v, links %+v", inTopic, inMain, links)
	}
	for _, link := range links {
		if link.SessionID != topic || link.Seq != inTopic[0] {
			t.Fatalf("%+v does not lead to %d", link, inTopic[0])
		}
	}
}

// replies are the messages of Kami that the owner can read in a chat, without the welcome.
func (d *messageDesk) replies(t *testing.T, chat string) (seqs []uint64) {
	t.Helper()
	artifact, err := d.native.SessionArtifact(t.Context(), chat)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range artifact.Events {
		if event.Type == "assistant/message" && visibleLearningMessage(event) && !strings.Contains(string(event.Data), "kami/welcome") {
			seqs = append(seqs, event.Seq)
		}
	}
	return seqs
}

// The Host stops at each point on the way, before it could note how far the message was.
// The next one brings every half once.
func TestAStoppedDeliveryEndsWithOneMessageInEach(t *testing.T) {
	const topicTurn, mainTurn = "in the topic's turn", "in the main chat's turn"
	for _, stop := range []string{"before the topic", topicTurn, "after the topic's reply", mainTurn, "before it is crossed off"} {
		t.Run(stop, func(t *testing.T) {
			var stopped atomic.Bool
			reached := make(chan struct{}, 8)
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				turn, text := topicTurn, "KM-41 is cancelled. The next one leaves at nine."
				if strings.Contains(string(body), "already written to the user in the topic") {
					turn, text = mainTurn, "Your flight is cancelled."
				}
				if turn == stop && !stopped.Load() {
					reached <- struct{}{}
					<-r.Context().Done()
					return
				}
				backgroundResponse(w, backgroundText(text))
			}))
			t.Cleanup(func() { model.CloseClientConnections(); model.Close() })

			root, main := t.TempDir(), uuid.NewString()
			d, topic := openTopicDesk(t, root, main, model.URL)
			state := d.b.service.Snapshot()
			state.MainSessionID = main
			m := proactive.OwnerMessage{ID: uuid.NewString(), Text: "KM-41 is cancelled.", Topic: "travel", TopicTitle: "Travel", Chat: topic.SessionID, Important: true, Chance: 0.9}
			state.Messages, state.Sent = []proactive.OwnerMessage{m}, []string{m.ID}
			for step, done := m, stop == "before the topic"; !done; {
				next, how, err := d.b.deliverOwnerMessage(t.Context(), state, step)
				if err != nil {
					t.Fatal(err)
				}
				step = next
				done = how == proactive.DeliveryDone || step.Reply != nil && stop == "after the topic's reply"
				select {
				case <-reached:
					done = true
				case <-time.After(5 * time.Millisecond):
				}
			}
			d.close(t)
			stopped.Store(true)
			if err := (proactive.FileStorage{Path: filepath.Join(root, ".dsh", "storages", "proactive.json")}).Save(state); err != nil {
				t.Fatal(err)
			}

			d, _ = openTopicDesk(t, root, main, model.URL)
			d.turn(t, true)
			d.arrived(t)
			d.oneInEach(t, topic.SessionID)
		})
	}
}

// Switching background work off while the topic writes its message holds back the line in
// the main chat, also over a restart. Switching it on brings the rest, and nothing twice.
func TestAMessageWaitsWhileBackgroundWorkIsOff(t *testing.T) {
	reached, release := make(chan struct{}, 8), make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), strings.TrimSpace(topicDeliveryInstruction)) {
			reached <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		backgroundResponse(w, backgroundText("Noted."))
	}))
	t.Cleanup(func() { model.CloseClientConnections(); model.Close() })
	root, main := t.TempDir(), uuid.NewString()
	d, topic := openTopicDesk(t, root, main, model.URL)
	state := d.b.service.Snapshot()
	d.close(t)
	m := proactive.OwnerMessage{ID: uuid.NewString(), Text: "KM-41 is cancelled.", Topic: "travel", TopicTitle: "Travel", Chat: topic.SessionID, Important: true, Chance: 0.9}
	state.MainSessionID, state.Messages, state.Sent = main, []proactive.OwnerMessage{m}, []string{m.ID}
	if err := (proactive.FileStorage{Path: filepath.Join(root, ".dsh", "storages", "proactive.json")}).Save(state); err != nil {
		t.Fatal(err)
	}
	held := func(when string, inTopic int) {
		t.Helper()
		time.Sleep(300 * time.Millisecond) // Far longer than a delivery takes here.
		if got := len(d.relays(t, topic.SessionID)); got != inTopic {
			t.Fatalf("%s: %d messages in the topic, not %d", when, got, inTopic)
		}
		if got := d.relays(t, main); len(got) != 0 || len(d.b.service.Snapshot().Messages) != 1 {
			t.Fatalf("%s: main %+v, waiting %+v", when, got, d.b.service.Snapshot().Messages)
		}
	}

	d, _ = openTopicDesk(t, root, main, model.URL)
	held("started, settings not known yet", 0)
	d.turn(t, false)
	held("started while off", 0)
	d.turn(t, true)
	select {
	case <-reached:
	case <-time.After(8 * time.Second):
		t.Fatal("the topic was not asked")
	}
	d.turn(t, false)
	close(release)
	eventually(t, "the topic's message is written", func() bool { return len(d.replies(t, topic.SessionID)) == 1 })
	held("switched off", 1)
	d.close(t)

	d, _ = openTopicDesk(t, root, main, model.URL)
	d.turn(t, false)
	held("restarted while off", 1)
	d.turn(t, true)
	d.arrived(t)
	d.oneInEach(t, topic.SessionID)
}

// The Agent is reminded of what it has sent, and gets news of the accounts that it used
// before a message about them goes out.
func TestTheAgentKnowsWhatItSentAndWhatIsNew(t *testing.T) {
	d := newMessageDesk(t)
	d.run(t, backgroundCall("message_owner", ownerMessage("Ada wants an answer today.", map[string]any{"topic": "work", "important": false})))
	d.arrived(t)
	section := d.b.sentMessages(t.Context(), d.b.service.Snapshot()).Text
	if !strings.Contains(section, "Ada wants an answer today.") || !strings.Contains(section, `"topic":"work"`) || strings.Count(section, `"messageId"`) != 1 {
		t.Fatal(section)
	}

	asked := make(chan []string, 4)
	d.b.copies = copiesFunc(func(ids []string) {
		asked <- ids
		if len(asked) > 1 {
			return // Only the first look finds something.
		}
		event := proactive.PluginEvent{EventInput: proactive.EventInput{Type: "connector.changes", Data: json.RawMessage(`{"items":[{"id":"re-ada","title":"Re: Ada, answered by the owner"}]}`)},
			Source: proactive.PluginSource{Kind: "connector", ConnectionID: "mail"}}
		if receipt, err := d.b.service.Notify(event); err != nil || !receipt.Accepted {
			t.Error(receipt, err)
		}
	})
	event := proactive.PluginEvent{EventInput: proactive.EventInput{Type: "connector.changes", Data: json.RawMessage(`{"items":[{"id":"ada","title":"Ada asks again"}]}`)},
		Source: proactive.PluginSource{Kind: "connector", ConnectionID: "mail"}}
	call := backgroundCall("message_owner", ownerMessage("Ada asks again.", nil))
	d.ready.Store(&call)
	if receipt, err := d.b.service.Notify(event); err != nil || !receipt.Accepted {
		t.Fatal(receipt, err)
	}
	d.ended(t)
	d.ended(t) // The news that came in between has a run of its own.
	if ids := <-asked; !slices.Equal(ids, []string{"mail"}) {
		t.Fatalf("looked at %v", ids)
	}
	artifact, err := d.b.artifact(t.Context(), d.b.service.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(artifact.Events)
	if !strings.Contains(string(data), "Not sent yet") {
		t.Fatal("the Agent was not told of the answer")
	}
	if len(d.relays(t, d.main)) != 0 || len(d.b.service.Snapshot().Sent) != 1 {
		t.Fatal("a matter that is dealt with reached the owner")
	}
}

type copiesFunc func(ids []string)

func (f copiesFunc) Refresh(_ context.Context, ids ...string) error { f(ids); return nil }
