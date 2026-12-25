package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/testsupport/clifixture"
)

type cliQuestionBackend struct {
	t         *testing.T
	recording string
}

func (b cliQuestionBackend) Pick(context.Context, cliagents.Request) (cliagents.Picked, error) {
	return cliagents.Picked{Account: cliagents.Account{ID: "fixture", CLI: cliagents.Codex, Enabled: true}}, nil
}
func (b cliQuestionBackend) Open(ctx context.Context, o cliagents.OpenSession) (*cliagents.Connection, error) {
	environment := clifixture.Environment(b.t, b.recording)
	conn, err := (driver.Codex{}).Open(ctx, driver.Options{Workspace: o.Workspace, SessionID: o.SessionID, Process: func(context.Context) (driver.Lease, error) { return driver.Lease{Environment: environment}, nil }})
	if err != nil {
		return nil, err
	}
	return &cliagents.Connection{Conn: conn, Completed: func() error { return nil }}, nil
}
func (cliQuestionBackend) Observe(string, driver.Event)                 {}
func (cliQuestionBackend) RanOut(string, string, time.Time)             {}
func (cliQuestionBackend) Forget(context.Context, string, string) error { return nil }
func (cliQuestionBackend) Activity() (bool, time.Time)                  { return false, time.Time{} }

func TestCLIQuestionsReachParentAndAnswerAcrossTurnEnd(t *testing.T) {
	for _, timing := range []string{"before-first-step", "during-turn", "after-turn"} {
		t.Run(timing, func(t *testing.T) { cliQuestionsAcrossTurnEnd(t, timing) })
	}
}

func cliQuestionsAcrossTurnEnd(t *testing.T, timing string) {
	recording := filepath.Join(t.TempDir(), "question.jsonl")
	// A real fixture subprocess speaks Codex's protocol. Keep its first turn
	// open long enough to ask two questions, then accept their answer as new work.
	data := `{"in":{"id":1,"jsonrpc":"2.0","method":"initialize","params":"$_"}}
{"out":{"id":1,"result":{}}}
{"in":{"jsonrpc":"2.0","method":"initialized"}}
{"in":{"id":2,"jsonrpc":"2.0","method":"thread/start","params":"$_"}}
{"out":{"id":2,"result":{"thread":{"id":"fixture"}}}}
{"in":{"id":3,"jsonrpc":"2.0","method":"turn/start","params":{"clientUserMessageId":"$m1","...":true}}}
{"out":{"id":3,"result":{"turn":{"id":"one"}}}}
{"out":{"method":"turn/started","params":{"threadId":"fixture","turn":{"id":"one"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"one","item":{"type":"userMessage","id":"user-one","clientId":"$m1"}}}}
{"after":500,"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"one","status":"completed"}}}}
{"in":{"id":4,"jsonrpc":"2.0","method":"turn/start","params":{"clientUserMessageId":"$m2","...":true}}}
{"out":{"id":4,"result":{"turn":{"id":"two"}}}}
{"out":{"method":"turn/started","params":{"threadId":"fixture","turn":{"id":"two"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"two","item":{"type":"userMessage","id":"user-two","clientId":"$m2"}}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"two","status":"completed"}}}}
`
	if timing != "after-turn" {
		end := strings.Index(data, `{"after":500`)
		data = data[:end] + `{"in":{"id":4,"jsonrpc":"2.0","method":"turn/steer","params":{"clientUserMessageId":"$m2","...":true}}}
{"out":{"id":4,"result":{"turnId":"one"}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"one","item":{"type":"userMessage","id":"user-two","clientId":"$m2"}}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"one","status":"completed"}}}}
`
	}
	if timing == "before-first-step" {
		data = strings.Replace(data, `{"out":{"method":"turn/started"`, `{"after":250,"out":{"method":"turn/started"`, 1)
	}
	if err := os.WriteFile(recording, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	notices := make(chan cliagent.Notice, 8)
	identities := make(chan string, 1)
	engine, err := cliagent.Open(t.Context(), cliagent.Options{Root: t.TempDir(), Backend: cliQuestionBackend{t, recording},
		Tools: func(_ enginebridge.SessionRef, identity string) driver.ToolServer {
			identities <- identity
			return driver.ToolServer{}
		},
		Notify: func(_ context.Context, notice cliagent.Notice) error { notices <- notice; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close(context.Background()) })
	options := enginebridge.SessionOptions{Parent: "parent-chat", Scope: "personal", Workspace: t.TempDir()}
	session, err := engine.Create(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	run, err := session.Submit(t.Context(), enginebridge.Input{Observations: []enginebridge.Observation{{Content: []enginebridge.ContentBlock{{Type: "text", Text: "work"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	var identity string
	select {
	case identity = <-identities:
	case <-time.After(5 * time.Second):
		t.Fatal("CLI did not launch")
	}
	catalog := cliToolCatalog{engine: engine, source: func(context.Context, cliagent.ToolSession) ([]agent.Tool, agentpreset.Selection, error) {
		return nil, agentpreset.Selection{}, nil
	}}
	resolved, err := catalog.resolve(t.Context(), identity)
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved.Tools) != 1 || resolved.Tools[0].Spec().Name != "ask_kami" {
		t.Fatalf("tools: %+v", resolved.Tools)
	}
	if timing == "during-turn" {
		deadline := time.After(5 * time.Second)
		for {
			state, err := session.Inspect(t.Context(), run)
			if err != nil {
				t.Fatal(err)
			}
			if state.Context == "applied" {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("turn did not apply input: %+v", state)
			case <-time.After(time.Millisecond):
			}
		}
	}
	var ids []string
	for _, question := range []string{"Which folder?", "Which format?"} {
		raw, _ := json.Marshal(map[string]string{"question": question})
		result, err := resolved.Tools[0].Execute(t.Context(), raw)
		if err != nil {
			t.Fatal(err)
		}
		var response struct {
			QuestionID string `json:"question_id"`
		}
		if json.Unmarshal([]byte(result), &response) != nil || response.QuestionID == "" || !strings.Contains(result, "The answer will arrive as a message") {
			t.Fatal(result)
		}
		ids = append(ids, response.QuestionID)
	}
	for range 2 {
		select {
		case notice := <-notices:
			if notice.Parent != options.Parent || notice.Question == nil {
				t.Fatalf("notice: %+v", notice)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("question did not wake parent")
		}
	}
	if timing == "after-turn" {
		deadline := time.After(5 * time.Second)
		for {
			state, err := session.Inspect(t.Context(), run)
			if err != nil {
				t.Fatal(err)
			}
			if busy, _ := engine.ExtraActivity(); !busy {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("did not wait: %+v", state)
			case <-time.After(time.Millisecond):
			}
		}
	}

	descriptor, err := engine.ResolveToolSession(t.Context(), identity)
	if err != nil {
		t.Fatal(err)
	}
	answer := enginebridge.InteractionAnswer{ID: ids[0], Answers: map[string][]string{ids[0]: {"folder-a"}}}
	if err = answerCLIQuestion(t.Context(), engine, "another-chat", descriptor, answer); err == nil {
		t.Fatal("foreign chat answered question")
	}
	reply := cliQuestionMessage{host: func() *hostCLIAgents { return &hostCLIAgents{Engine: engine} }, parent: options.Parent}
	raw, _ := json.Marshal(cliQuestionReply{AgentID: session.Ref().Handle, QuestionID: ids[0], Message: "folder-a"})
	if _, err = reply.Execute(t.Context(), raw); err != nil {
		t.Fatal(err)
	}
	remaining, err := engine.Questions(t.Context(), run)
	if err != nil || len(remaining) != 1 || remaining[0].ID != ids[1] {
		t.Fatalf("questions: %+v %v", remaining, err)
	}
	deadline := time.After(5 * time.Second)
	for {
		if busy, _ := engine.ExtraActivity(); !busy {
			break
		}
		select {
		case <-deadline:
			t.Fatal("answer did not complete its turn")
		case <-time.After(time.Millisecond):
		}
	}
	if err = session.Cancel(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	remaining, err = engine.Questions(t.Context(), run)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("stop left questions open: %+v %v", remaining, err)
	}
	deadline = time.After(5 * time.Second)
	for {
		if _, err = engine.ResolveToolSession(t.Context(), identity); err != nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("stopped task still authorized")
		case <-time.After(time.Millisecond):
		}
	}
}
