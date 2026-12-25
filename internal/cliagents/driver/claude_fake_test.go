package driver_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// fakeVariable makes the test program act like Claude Code: it queues messages, joins
// them, gives them back on an interrupt, drops those it has had before, and keeps its
// record, in the order that the real 2.1.358 does all this. Every step takes a random
// time. Its value is how often it dies, in thousandths of the steps.
const fakeVariable = "KAMI_TEST_CLAUDE"

// followsVariable makes another turn follow the first at once. What the program writes
// from the end of the first turn on arrives only when the second is in the record, as if
// it were read late. The value is the turnOrigin of the second turn.
const followsVariable = "KAMI_TEST_CLAUDE_FOLLOWS"

func fakeEnvironment(t *testing.T, deaths int) driver.Environment {
	env := clifixture.Environment(t, "none")
	env.Variables = slices.DeleteFunc(env.Variables, func(entry string) bool { return strings.HasPrefix(entry, clifixture.RecordingVariable) })
	// Built for finding races, a program otherwise waits a second before it ends.
	env.Variables = append(env.Variables, fmt.Sprintf("%s=%d", fakeVariable, deaths), "GORACE=atexit_sleep_ms=0")
	return env
}

type fakeClaude struct {
	mu      sync.Mutex // also keeps the lines in order
	record  string
	deaths  int
	queue   []string        // messages that wait
	had     map[string]bool // it only repeats these
	own     int             // turns about commands in the background that have ended
	running bool
	stop    chan struct{} // closed to abort the turn
	wake    chan struct{}
	ended   bool // the input
	tasks   int

	unwritten []byte // of the record
	writing   bool

	follows bool // see followsVariable
	origin  string
	holding bool
	held    []byte
}

type fields = map[string]any

func beClaude(deaths string) {
	f := &fakeClaude{had: map[string]bool{}, wake: make(chan struct{}, 1), origin: "task_notification"}
	f.deaths, _ = strconv.Atoi(deaths)
	if origin, found := os.LookupEnv(followsVariable); found {
		f.follows, f.origin = true, origin
	}
	folder := filepath.Join(os.Getenv("HOME"), "projects", "-work")
	_ = os.MkdirAll(folder, 0o700)
	for index, argument := range os.Args {
		if argument != "--resume" && argument != "--session-id" {
			continue
		}
		f.record = filepath.Join(folder, os.Args[index+1]+".jsonl")
		data, err := os.ReadFile(f.record)
		if (argument == "--resume") != (err == nil) {
			fmt.Fprintln(os.Stderr, "the session is", argument, "and its file", err)
			os.Exit(1)
		}
		for _, id := range idsIn(data) {
			f.had[id] = true
		}
		if argument == "--resume" && len(f.had) == 0 {
			fmt.Fprintln(os.Stderr, "No conversation found")
			os.Exit(1)
		}
	}
	go f.listen()
	for {
		f.mu.Lock()
		messages, own, ended := f.queue, f.own, f.ended && f.tasks == 0
		switch {
		case len(messages) > 0:
			f.queue = nil
		case own > 0:
			f.own--
		case ended:
			f.write()
			os.Exit(0)
		default:
			f.mu.Unlock()
			<-f.wake
			continue
		}
		f.running, f.stop = true, make(chan struct{})
		stop := f.stop
		f.mu.Unlock()
		f.turn(messages, stop)
	}
}

// idsIn returns the ids of the messages in a record.
func idsIn(record []byte) []string {
	var ids []string
	for line := range slices.Values(splitLines(record)) {
		var row struct {
			Type, UUID string
			Merged     []string `json:"mergedSendUuids"`
			Origin     string   `json:"turnOrigin"`
			Attachment struct {
				Source string `json:"source_uuid"`
			}
			Message struct{ Content any }
		}
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		if _, text := row.Message.Content.(string); row.Type == "user" && text && row.Origin != "task_notification" {
			ids = append(append(ids, row.Merged...), row.UUID)
		}
		if row.Attachment.Source != "" {
			ids = append(ids, row.Attachment.Source)
		}
	}
	return ids
}

func splitLines(data []byte) [][]byte {
	var lines [][]byte
	for start := 0; start < len(data); {
		end := start
		for end < len(data) && data[end] != '\n' {
			end++
		}
		lines = append(lines, data[start:end])
		start = end + 1
	}
	return lines
}

// say writes a line. The caller holds the mutex.
func (f *fakeClaude) say(line fields) {
	data, _ := json.Marshal(line)
	data = append(data, '\n')
	if f.holding {
		f.held = append(f.held, data...)
		return
	}
	if f.dies() {
		_, _ = os.Stdout.Write(data[:rand.IntN(len(data))])
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	}
	_, _ = os.Stdout.Write(data)
}

// keep adds to the record, which is written a moment later, as the real one does it.
func (f *fakeClaude) keep(row fields) {
	data, _ := json.Marshal(row)
	if f.unwritten = append(append(f.unwritten, data...), '\n'); f.writing {
		return
	}
	f.writing = true
	time.AfterFunc(time.Duration(rand.IntN(30))*time.Millisecond, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.write()
	})
}

func (f *fakeClaude) write() {
	file, err := os.OpenFile(f.record, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		panic(err)
	}
	data := f.unwritten
	f.unwritten, f.writing = nil, false
	died := f.dies()
	if died && len(data) > 0 {
		data = data[:rand.IntN(len(data))]
	}
	_, _ = file.Write(data)
	_ = file.Close()
	if died {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	}
}

func (f *fakeClaude) dies() bool { return rand.IntN(1000) < f.deaths }

func (f *fakeClaude) at(message, state string) {
	f.say(fields{"type": "command_lifecycle", "command_uuid": message, "state": state})
}

func (f *fakeClaude) repeat(message string) {
	f.say(fields{"type": "user", "isReplay": true, "uuid": message, "message": fields{"content": "x"}})
}

func (f *fakeClaude) nudge() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *fakeClaude) listen() {
	input := bufio.NewReader(os.Stdin)
	for {
		data, err := input.ReadBytes('\n')
		f.mu.Lock()
		if err != nil {
			f.ended = true
			f.mu.Unlock()
			f.nudge()
			return
		}
		var line struct {
			Type, UUID string
			Request    struct {
				Subtype string
				Cancel  bool `json:"cancel_queued"`
			}
			ID string `json:"request_id"`
		}
		_ = json.Unmarshal(data, &line)
		answer := func(value any) {
			f.say(fields{"type": "control_response", "response": fields{"subtype": "success", "request_id": line.ID, "response": value}})
		}
		switch {
		case line.Request.Subtype == "initialize":
			answer(fields{"models": []fields{{"value": "default"}}})
		case line.Request.Subtype == "interrupt":
			withdrawn := f.queue
			if !line.Request.Cancel {
				withdrawn = nil
			}
			f.queue = f.queue[len(withdrawn):]
			for _, message := range withdrawn {
				f.at(message, "cancelled")
			}
			answer(fields{"cancelled": append([]string{}, withdrawn...), "still_queued": []string{}})
			if f.running && f.stop != nil {
				close(f.stop)
				f.stop = nil
			}
		case line.Type == "user" && f.had[line.UUID]:
			f.repeat(line.UUID)
		case line.Type == "user":
			f.had[line.UUID] = true
			// The real one also notes this first.
			f.keep(fields{"type": "queue-operation", "operation": "enqueue"})
			f.at(line.UUID, "queued")
			f.queue = append(f.queue, line.UUID)
		}
		f.mu.Unlock()
		f.nudge()
	}
}

// works lets some time pass and reports whether the turn may go on.
func works(stop chan struct{}) bool {
	select {
	case <-stop:
		return false
	case <-time.After(time.Duration(rand.IntN(6000)) * time.Microsecond):
		return true
	}
}

func (f *fakeClaude) turn(messages []string, stop chan struct{}) {
	all := messages
	id := uuid.NewString()
	f.mu.Lock()
	last := len(messages) - 1
	for _, message := range messages[:max(0, last)] {
		f.repeat(message)
	}
	for _, message := range messages {
		f.at(message, "started")
	}
	f.say(fields{"type": "system", "subtype": "status", "status": "requesting", "user_message_uuids": messages, "uuid": id})
	f.mu.Unlock()
	alive := works(stop)
	f.mu.Lock()
	switch len(messages) {
	case 0:
		f.keep(fields{"type": "user", "uuid": id, "turnOrigin": f.origin, "message": fields{"content": "It ended."}})
		if f.holding {
			f.write()
			_, _ = os.Stdout.Write(f.held)
			f.holding, f.held = false, nil
		}
	case 1:
		f.keep(fields{"type": "user", "uuid": messages[0], "message": fields{"content": "x"}})
		f.repeat(messages[0])
	default:
		f.repeat(messages[last])
		f.keep(fields{"type": "user", "uuid": messages[last], "mergedSendUuids": messages[:last], "message": fields{"content": "x"}})
	}
	f.mu.Unlock()
	for step := range rand.IntN(4) {
		if alive = alive && works(stop); !alive {
			break
		}
		call := fmt.Sprintf("%s-%d", id, step)
		f.mu.Lock()
		f.say(fields{"type": "assistant", "message": fields{"id": id, "content": []fields{{"type": "tool_use", "id": call, "name": "Bash", "input": fields{}}}}})
		f.mu.Unlock()
		if alive = works(stop); !alive {
			break
		}
		f.mu.Lock()
		f.say(fields{"type": "user", "message": fields{"content": []fields{{"type": "tool_result", "tool_use_id": call, "content": "ok"}}}})
		joining := f.queue
		f.queue = nil
		for _, message := range joining {
			f.keep(fields{"type": "attachment", "uuid": uuid.NewString(), "attachment": fields{"type": "queued_command", "prompt": "x", "source_uuid": message}})
			f.repeat(message)
			f.at(message, "started")
		}
		all = append(slices.Clone(all), joining...)
		f.mu.Unlock()
	}
	alive = alive && works(stop)
	f.mu.Lock()
	defer f.mu.Unlock()
	state := "completed"
	if f.stop == nil {
		alive = false // It was stopped by now.
	}
	if alive {
		f.say(fields{"type": "assistant", "message": fields{"id": id, "content": []fields{{"type": "text", "text": "Done."}}}})
		f.keep(fields{"type": "assistant", "uuid": uuid.NewString(), "message": fields{"id": id, "stop_reason": "end_turn", "content": []fields{{"type": "text", "text": "Done."}}}})
		if len(messages) > 0 && rand.IntN(4) == 0 {
			f.background()
		}
		if f.follows {
			f.follows, f.holding = false, true
			f.own++
		}
		f.say(fields{"type": "result", "subtype": "success", "terminal_reason": "completed", "result": "Done."})
	} else {
		state = "cancelled"
		f.say(fields{"type": "result", "subtype": "error_during_execution", "is_error": true, "terminal_reason": "aborted_tools"})
	}
	f.running, f.stop = false, nil
	for _, message := range all {
		f.at(message, state)
	}
}

func (f *fakeClaude) background() {
	tell := func() {
		f.say(fields{"type": "system", "subtype": "background_tasks_changed", "tasks": slices.Repeat([]fields{{"description": "build"}}, f.tasks)})
	}
	f.tasks++
	tell()
	go func() {
		time.Sleep(time.Duration(rand.IntN(60)) * time.Millisecond)
		f.mu.Lock()
		f.tasks--
		tell()
		f.mu.Unlock()
		time.Sleep(time.Duration(rand.IntN(3)) * time.Millisecond)
		f.mu.Lock()
		f.own++
		f.mu.Unlock()
		f.nudge()
	}()
}
