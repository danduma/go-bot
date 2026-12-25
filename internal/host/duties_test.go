package host

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/approvals"
	"kami/internal/board"
	"kami/internal/hostruntime"
	"kami/internal/topics"
)

// publishTool asks for the owner's button from the place that the Host works out, as
// the tools of a connected account do.
type publishTool struct {
	desk   *approvalDesk
	origin func() approvals.Origin
}

func (publishTool) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "publish", Description: "Publish a post.", Parameters: json.RawMessage(`{"type":"object"}`)}
}
func (publishTool) Validate(json.RawMessage) error { return nil }
func (t publishTool) Execute(context.Context, json.RawMessage) (string, error) {
	_, err := t.desk.Create(approvals.Draft{Kind: "publish", Origin: t.origin(), Card: approvals.Card{Title: "Publish the post?", Detail: "Hello"}})
	return approvals.WaitText, err
}

// The owner tells Kami in one chat; the work, the button and the result are in the topic's.
func TestADutyRunsInItsTopicAndAsksThere(t *testing.T) {
	root, main := t.TempDir(), uuid.NewString()
	rule := "DTSTART:" + time.Now().UTC().Add(4*time.Second).Format("20060102T150405") + "Z\nRRULE:FREQ=WEEKLY"
	set, _ := json.Marshal(map[string]any{"action": "set_duty", "slug": "work", "title": "Draft posts", "when": "schedule", "rrule": rule,
		"instructions": "Draft a post. Ask before publishing.", "ask_first": true})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		text := string(body)
		last := func(part string) int { return strings.LastIndex(text, part) }
		answered := last(`"function_call_output"`)
		switch {
		case last("Kami made it") > answered:
			backgroundResponse(w, backgroundText("The post is out."))
		case last("[SCHEDULE REMINDER") > answered:
			backgroundResponse(w, backgroundCall("publish", map[string]string{}))
		case last("[SCHEDULE REMINDER") >= 0:
			backgroundResponse(w, backgroundText("The post waits for your button."))
		case answered >= 0:
			backgroundResponse(w, backgroundText("I will do that."))
		default:
			backgroundResponse(w, backgroundCall("topics", json.RawMessage(set)))
		}
	}))
	t.Cleanup(func() { backend.CloseClientConnections(); backend.Close() })
	f := newBackgroundFixture(t, root, main, backend.URL)
	pages, err := board.Open(filepath.Join(root, "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	desk, err := openApprovals(filepath.Join(root, "approvals.sqlite"), f.native, pages)
	if err != nil {
		t.Fatal(err)
	}
	var made atomic.Int32
	desk.Register("publish", func(context.Context, approvals.Request) (string, error) { made.Add(1); return "Published.", nil })
	if err := desk.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = desk.Close(context.Background()) })

	service := topics.New(memory.NewFolder(filepath.Join(root, "memory")), filepath.Join(root, ".dsh", "storages", "topics.json"), topicChats{native: f.native, root: root, claim: (&sessionformat.ProcessClaims{}).Acquire})
	if err := service.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.native.Schedule.SetSessionTargetCheck(f.native.ValidateScheduleDestination)
	duties, err := topics.NewDuties(service, f.native.Schedule, filepath.Join(root, ".dsh", "storages", "duties.json"), func(topic topics.Topic) { f.native.PublishHostEvent("topics.changed", topic) })
	if err != nil {
		t.Fatal(err)
	}
	build := f.native.Build
	f.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err != nil {
			return nil, err
		}
		runtime.Factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
			return append(topicTools(service, duties, agentpreset.Selection{}), publishTool{desk, func() approvals.Origin {
				origin := approvals.Origin{Chat: id}
				if paths := remindedDuties(duties, runtime.OpenTurnEvents()); len(paths) > 0 && duties.AskFirst(paths) {
					origin.Duty = paths[0]
				}
				return origin
			}}), nil
		}
		runtime.TurnCommitted = func(events []sessionformat.Event) { recordDuties(duties, id, events) }
		return runtime, nil
	}

	asked := uuid.NewString()
	chat, err := f.native.Activate(f.ctx, asked, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chat.SubmitText(f.ctx, "Draft a post every week."); err != nil {
		t.Fatal(err)
	}
	topic, err := service.Get("work")
	if err != nil {
		t.Fatal(err)
	}
	var waiting []approvals.Request
	waitBackground(t, func() bool { waiting, _ = desk.Waiting(); return len(waiting) == 1 })
	r := waiting[0]
	if r.Chat != topic.SessionID || r.Duty != "topics/work/duties/draft-posts.md" || made.Load() != 0 {
		t.Fatalf("%+v, made %d times", r, made.Load())
	}
	result := func() *topics.DutyResult {
		rows, err := duties.List("work")
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
		return rows[0].Last
	}
	waitBackground(t, func() bool { return result() != nil })
	if last := result(); last.Outcome != "completed" || last.Text != "The post waits for your button." || last.SessionID != topic.SessionID || last.MessageID == "" {
		t.Fatalf("%+v", last)
	}
	for range 2 {
		if _, err := desk.Answer(r.ID, r.Hash, true); err != nil {
			t.Fatal(err)
		}
	}
	journal := func(id string) string {
		artifact, err := f.native.SessionArtifact(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(artifact.Events)
		return string(raw)
	}
	waitBackground(t, func() bool { return strings.Contains(journal(topic.SessionID), "The post is out.") })
	if made.Load() != 1 || strings.Contains(journal(asked), "SCHEDULE REMINDER") {
		t.Fatal("made", made.Load(), "times, or the duty ran in the chat that set it")
	}
}

func TestAFailedDutySaysSo(t *testing.T) {
	_, service := topicFixture(t)
	duties := dutiesFor(t, service)
	duty, err := duties.Set(t.Context(), "work", topics.DutyChange{Title: "Posts", When: "schedule", Instructions: "Draft.", Schedule: "DTSTART:20990105T090000Z\nRRULE:FREQ=WEEKLY"})
	if err != nil {
		t.Fatal(err)
	}
	message, _ := json.Marshal(map[string]any{"id": "m", "source": map[string]string{"kind": "schedule"},
		"content": []map[string]string{{"type": "text", "text": "[SCHEDULE REMINDER]\nThis is\nschedule_id_json: \"" + duty.ScheduleID + "\"\n"}}})
	recordDuties(duties, "chat", []sessionformat.Event{{Type: "user/message", Data: message},
		{Type: "turn/end", Seq: 1, Data: json.RawMessage(`{"turn":1,"reason":{"kind":"error","error":{"message":"the model is not available"}}}`)}})
	rows, err := duties.List("work")
	if err != nil || rows[0].Last == nil || rows[0].Last.Outcome != "failed" || rows[0].Last.Error != "the model is not available" {
		t.Fatalf("%+v %v", rows, err)
	}
}

func TestTheTopicsToolSetsDutiesOnlyForTheOwner(t *testing.T) {
	_, service := topicFixture(t)
	duties := dutiesFor(t, service)
	set := json.RawMessage(`{"action":"set_duty","slug":"travel","title":"Fares","when":"news","instructions":"Tell me when fares fall."}`)
	background := topicTools(service, nil, agentpreset.Selection{})[0]
	if _, err := background.Execute(t.Context(), set); err == nil || strings.Contains(string(background.Spec().Parameters), "set_duty") {
		t.Fatal("the background Agent set a duty")
	}
	tool := topicTools(service, duties, agentpreset.Selection{})[0]
	call := func(args string) string {
		t.Helper()
		out, err := tool.Execute(t.Context(), json.RawMessage(args))
		if err != nil {
			t.Fatal(args, err)
		}
		return out
	}
	call(string(set))
	if section, _ := newsDuties(duties); !strings.Contains(section.Text, "Tell me when fares fall.") {
		t.Fatal(section.Text)
	}
	call(`{"action":"pause_duty","slug":"travel","duty":"fares"}`)
	if section, _ := newsDuties(duties); strings.Contains(section.Text, "fares fall") {
		t.Fatal("a paused duty reached the background Agent")
	}
	if out := call(`{"action":"list"}`); !strings.Contains(out, `"paused":true`) {
		t.Fatal(out)
	}
	call(`{"action":"remove_duty","slug":"travel","duty":"fares"}`)
	if out := call(`{"action":"list"}`); strings.Contains(out, "fares") {
		t.Fatal(out)
	}
	if out := call(`{"action":"create","starter":"marketing"}`); !strings.Contains(out, `"title":"Marketing"`) || !strings.Contains(out, "Draft posts") {
		t.Fatal(out)
	}
	if rows, err := duties.List("marketing"); err != nil || len(rows) != 0 {
		t.Fatal("suggested duties were turned on", rows, err)
	}
	for _, args := range []string{`{"action":"pause_duty","slug":"travel"}`, `{"action":"set_duty","title":"x"}`, `{"action":"list","starter":"marketing"}`} {
		if err := tool.(topicTool).Validate(json.RawMessage(args)); err == nil {
			t.Error("accepted", args)
		}
	}
}

func dutiesFor(t *testing.T, service *topics.Service) *topics.Duties {
	t.Helper()
	root := t.TempDir()
	f := newBackgroundFixture(t, root, uuid.NewString(), "http://127.0.0.1:1", false)
	duties, err := topics.NewDuties(service, f.native.Schedule, filepath.Join(root, "duties.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return duties
}
