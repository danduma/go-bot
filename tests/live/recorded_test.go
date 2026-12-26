package live

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"kami/internal/executor"
	"kami/internal/testsupport/clifixture"
)

// The steps have to be right before anybody spends quota on them. This is a Codex that
// plays a recording for each of its processes, through the real driver.
func TestStepsWithARecordedCodex(t *testing.T) {
	models, quota, work, again, forget := tape{}, tape{}, tape{}, tape{}, tape{}
	models.greet()
	models.call("model/list", `{"data":[{"id":"gpt","model":"gpt","displayName":"GPT","isDefault":true}]}`)
	quota.greet()
	quota.call("account/rateLimits/read", `{"rateLimits":{"limitId":"codex","primary":{"usedPercent":10,"windowDurationMins":300}}}`)

	work.greet()
	work.call("thread/start", `{"thread":{"id":"thread"}}`)
	work.begin("one")
	work.end("Heron.")
	work.begin("two")
	work.item("started", `{"type":"webSearch","id":"s2","query":"rest"}`)
	work.message("turn/steer", "two")
	work.end("The purple command has ended.")
	work.begin("three")
	work.item("started", `{"type":"webSearch","id":"s3","query":"rest"}`)
	work.call("turn/interrupt", `{}`)
	work.tell("turn/completed", `"turn":{"id":"three","status":"interrupted"}`)
	work.begin("four")
	work.item("started", `{"type":"webSearch","id":"s4","query":"rest"}`) // Here it is killed.

	again.greet()
	again.call("thread/resume", `{"thread":{"id":"thread"}}`)
	again.call("thread/turns/list", `{"data":[{"id":"one","status":"completed"},{"id":"two","status":"completed"},{"id":"three","status":"interrupted","completedAt":1},{"id":"four","status":"interrupted","completedAt":2}]}`)
	again.begin("five")
	again.end("Heron")
	forget.greet()
	forget.call("thread/delete", `{}`)

	folder := t.TempDir()
	for index, tape := range []*tape{&models, &quota, &work, &again, &forget} {
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprint(index+1)), []byte(tape.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := clifixture.Environment(t, "none")
	programs := &oneAfterAnother{folder: folder}
	env.Programs = programs
	t.Run("steps", func(t *testing.T) { (&agent{T: t, cli: "codex", env: env}).steps() })
	if started := programs.started.Load(); started != 5 {
		t.Fatalf("%d processes were started, not 5", started)
	}
}

// oneAfterAnother gives each process the next recording.
type oneAfterAnother struct {
	folder  string
	started atomic.Int32
}

func (o *oneAfterAnother) Program(access executor.Access, environment []string, path string, arguments ...string) (*executor.Program, error) {
	recording := clifixture.RecordingVariable + "=" + filepath.Join(o.folder, fmt.Sprint(o.started.Add(1)))
	return clifixture.Unconfined{}.Program(access, append(environment, recording), path, arguments...)
}

type tape struct {
	strings.Builder
	calls, messages int
	turn            string
}

func (t *tape) call(method, result string) { t.request(method, `"$_"`, result) }

func (t *tape) request(method, line, result string) {
	t.calls++
	fmt.Fprintf(t, `{"in":{"id":%d,"method":%q,"params":%s,"...":true}}`+"\n", t.calls, method, line)
	fmt.Fprintf(t, `{"out":{"id":%d,"result":%s}}`+"\n", t.calls, result)
}

func (t *tape) greet() {
	t.call("initialize", `{}`)
	t.WriteString(`{"in":{"method":"initialized","...":true}}` + "\n")
}

func (t *tape) tell(method, params string) {
	fmt.Fprintf(t, `{"out":{"method":%q,"params":{"threadId":"thread",%s}}}`+"\n", method, params)
}

func (t *tape) item(state, item string) {
	t.tell("item/"+state, fmt.Sprintf(`"turnId":%q,"item":%s`, t.turn, item))
}

func (t *tape) message(method, turn string) {
	t.messages++
	id := fmt.Sprintf("$m%d", t.messages)
	t.request(method, fmt.Sprintf(`{"clientUserMessageId":%q,"...":true}`, id), fmt.Sprintf(`{"turnId":%q,"turn":{"id":%[1]q}}`, turn))
	if t.turn != turn {
		t.turn = turn
		t.tell("turn/started", fmt.Sprintf(`"turn":{"id":%q}`, turn))
	}
	t.item("completed", fmt.Sprintf(`{"type":"userMessage","id":"u%d","clientId":%q}`, t.messages, id))
}

func (t *tape) begin(turn string) { t.message("turn/start", turn) }

func (t *tape) end(said string) {
	t.item("completed", fmt.Sprintf(`{"type":"agentMessage","id":"a-%s","text":%q}`, t.turn, said))
	t.tell("turn/completed", fmt.Sprintf(`"turn":{"id":%q,"status":"completed"}`, t.turn))
}
