package driver_test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

var raceTime = flag.Duration("race-time", 4*time.Second, "how long each session of TestClaudeLosesAndRepeatsNothing goes on")

// Sessions do everything at random moments: messages alone and in bursts, during a turn
// and at its end, interrupts, waits after which the process is closed, new versions, and
// a Claude that dies. In the end Claude's own record must have each message exactly once
// if it was reported as applied, and never if it was not.
func TestClaudeLosesAndRepeatsNothing(t *testing.T) {
	for _, deaths := range []int{0, 0, 0, 2, 5, 20} {
		t.Run(fmt.Sprintf("dies at %d of 1000 steps", deaths), func(t *testing.T) {
			t.Parallel()
			race(t, deaths)
		})
	}
}

type racer struct {
	*testing.T
	env     driver.Environment
	conn    driver.Conn
	heard   *clifixture.Listener
	rest    time.Duration
	events  [][]driver.Event // of the sessions that have ended
	applied map[string]int
	refused map[string]int
	unsent  map[string]bool
	sent    []string
}

func race(t *testing.T, deaths int) {
	r := &racer{T: t, env: fakeEnvironment(t, deaths), applied: map[string]int{}, refused: map[string]int{}, unsent: map[string]bool{}}
	r.open()
	for start := time.Now(); time.Since(start) < *raceTime || !r.enough(deaths) && time.Since(start) < time.Minute; {
		switch dice := rand.IntN(100); {
		case dice < 25:
			for range 1 + rand.IntN(3) {
				r.send(uuid.NewString())
			}
		case dice < 50:
			// At the moment when the turn ends, or when the process may be closed.
			r.await(driver.TurnEnded)
			time.Sleep(time.Duration(rand.IntN(2)) * r.rest)
			r.send(uuid.NewString())
		case dice < 56:
			// It can end while this is written.
			_ = r.conn.Interrupt(t.Context())
		case dice < 57:
			r.end()
			r.open()
		case dice < 65:
			time.Sleep(time.Duration(rand.IntN(60)) * time.Millisecond)
		case dice < 70:
			if message := r.withdrawn(); message != "" {
				r.send(message)
			}
		default:
			time.Sleep(time.Duration(rand.IntN(8000)) * time.Microsecond)
		}
	}
	r.end()
	r.judge(deaths)
}

func (r *racer) open() {
	r.Helper()
	for range 50 {
		options := driver.Options{Workspace: r.env.Files, Process: func(context.Context) (driver.Lease, error) {
			born := time.Now()
			life := time.Duration(rand.IntN(4000)) * time.Millisecond
			return driver.Lease{Environment: r.env, Outdated: func() bool { return time.Since(born) > life }}, nil
		}}
		// As the engine does, go on with the session if a message is in it.
		if r.conn != nil && len(r.record()) > 0 {
			options.SessionID = r.conn.SessionID()
		}
		r.rest = time.Duration(rand.IntN(40)) * time.Millisecond
		conn, err := driver.OpenClaude(r.Context(), options, r.rest, 10*time.Millisecond)
		if err == nil {
			r.conn, r.heard = conn, clifixture.Listen(r.T, conn)
			return
		}
		if exit := (driver.Exit{}); !errors.As(err, &exit) || exit.Signal != "killed" {
			r.Fatal(err)
		}
	}
	r.Fatal("it never starts")
}

// await waits a while for the next event of a kind.
func (r *racer) await(kind driver.Kind) {
	before, _ := r.heard.So()
	for range 300 {
		events, ended := r.heard.So()
		if ended || slices.ContainsFunc(events[len(before):], func(e driver.Event) bool { return e.Kind == kind }) {
			return
		}
		time.Sleep(100 * time.Microsecond)
	}
}

func (r *racer) send(id string) {
	ctx := r.Context()
	if rand.IntN(10) == 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(rand.IntN(300))*time.Microsecond)
		defer cancel()
	}
	err := r.conn.Send(ctx, driver.Message{ID: id, Text: "x"})
	if err == nil {
		r.sent = append(r.sent, id)
		return
	}
	r.unsent[id] = true
	if _, ended := r.heard.So(); ended {
		r.end()
		r.open()
	}
}

// withdrawn returns a message that was refused, and not sent since.
func (r *racer) withdrawn() string {
	events, _ := r.heard.So()
	for _, event := range slices.Backward(events) {
		if event.Kind == driver.Refused && slices.Index(r.sent, event.MessageID) >= 0 {
			count := 0
			for _, e := range events {
				if (e.Kind == driver.Refused || e.Kind == driver.Applied) && e.MessageID == event.MessageID {
					count++
				}
			}
			times := 0
			for _, id := range r.sent {
				if id == event.MessageID {
					times++
				}
			}
			if times == count {
				return event.MessageID
			}
		}
	}
	return ""
}

func (r *racer) end() {
	r.Helper()
	if err := r.conn.Close(); err != nil {
		r.Error(err)
	}
	r.events = append(r.events, r.heard.Rest())
}

func (r *racer) record() []string {
	files, _ := filepath.Glob(filepath.Join(r.env.Private, "projects", "*", "*.jsonl"))
	var ids []string
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			r.Fatal(err)
		}
		ids = append(ids, idsIn(data)...)
	}
	return ids
}

// enough reports whether everything that can go wrong was tried.
func (r *racer) enough(deaths int) bool {
	now, _ := r.heard.So()
	turns, seen := 0, map[string]bool{}
	for _, events := range append(slices.Clone(r.events), now) {
		for _, e := range events {
			seen[string(e.Kind)+string(e.Outcome)] = true
			if e.Kind == driver.TurnStarted {
				turns++
			}
			if e.Kind == driver.Applied && e.TurnID != e.MessageID {
				seen["joined"] = true
			}
		}
	}
	return turns >= 20 && seen["joined"] && seen[string(driver.Refused+"cancelled")] && seen[string(driver.TurnEnded+"cancelled")] && (deaths < 5 || seen[string(driver.TurnEnded+"failed")])
}

func (r *racer) judge(deaths int) {
	outcomes := map[driver.Outcome]int{}
	turns, joined := 0, 0
	for _, events := range r.events {
		turn, fine := "", false
		for index, e := range events {
			wrong := func(what string) { r.Errorf("%s: event %d of\n%s", what, index, clifixture.Describe(events)) }
			switch e.Kind {
			case driver.TurnStarted:
				if turn != "" {
					wrong("a turn started in another one")
				}
				turn = e.TurnID
				turns++
			case driver.TurnEnded:
				if turn == "" || turn != e.TurnID {
					wrong("another turn ended")
				}
				turn = ""
				outcomes[e.Outcome]++
				if (e.Outcome == driver.Failed) != (e.Failure != nil) || e.Outcome == driver.Failed && (deaths == 0 || e.Failure.Code != driver.Crashed) {
					wrong("a turn failed")
				}
			case driver.Applied:
				r.applied[e.MessageID]++
				if e.TurnID != turn {
					wrong("a message was applied in another turn")
				}
				if e.TurnID != e.MessageID {
					joined++
				}
			case driver.Refused:
				r.refused[e.MessageID]++
			case driver.Exited:
				fine = index == len(events)-1
				if turn != "" || e.Failure != nil && deaths == 0 {
					wrong("the session ended badly")
				}
			}
			if r.Failed() {
				return
			}
		}
		if !fine {
			r.Fatalf("the events do not end well:\n%s", clifixture.Describe(events))
		}
	}
	recorded, sent := map[string]int{}, map[string]int{}
	for _, id := range r.record() {
		recorded[id]++
	}
	for _, id := range r.sent {
		sent[id]++
	}
	wrong := 0
	for id := range sent {
		if r.applied[id]+r.refused[id] != sent[id] || r.applied[id] != recorded[id] || r.applied[id] > 1 {
			wrong++
			r.Errorf("%s was sent %d times, applied %d and refused %d, and is recorded %d times", id, sent[id], r.applied[id], r.refused[id], recorded[id])
		}
	}
	for id := range r.unsent {
		if sent[id] == 0 && recorded[id]+r.applied[id]+r.refused[id] > 0 {
			r.Errorf("%s was not sent, and is recorded %d times", id, recorded[id])
		}
	}
	if !r.enough(deaths) {
		r.Errorf("too little happened")
	}
	r.Logf("%d messages, %d applied, %d of them in a running turn, %d refused, %d not sent; %d turns: %v; %d sessions; %d wrong",
		len(sent), len(r.applied), joined, len(r.refused), len(r.unsent), turns, outcomes, len(r.events), wrong)
}
