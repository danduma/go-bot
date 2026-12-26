//go:build sim

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/internal/hostruntime"
)

// SimPath is where the simulator reaches a running Host. The routes use the
// Host's normal sign-in, and the ordinary build has none of them.
const SimPath = "/internal/sim/"

const maxSimInput = 64 << 20 // the items or messages of a whole life

// simFormats lets a simulator that is newer than the Host see how to fill it.
// Change a value together with what it describes.
var simFormats = map[string]string{
	"memory":   "notes",      // memory/**/*.md, see harness/memory/guide.md
	"requests": "json lines", // recordedRequest
}

// routes are named in the answer of SimPath itself. There is none for the
// buttons of the owner: approvals.Path is the way that their own client takes.
func (s *simulation) routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"clock":    s.clockHTTP,
		"policy":   s.policyHTTP,
		"items":    s.itemsHTTP,
		"idle":     s.idleHTTP,
		"context":  s.contextHTTP,
		"chats":    s.chatsHTTP,
		"failures": s.failuresHTTP,
		"inbox":    s.inboxHTTP,
		"worker":   s.workerHTTP,
	}
}

func (s *simulation) serve(next http.Handler, host driven) http.Handler {
	s.host.Store(&host)
	routes := s.routes()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, simulated := strings.CutPrefix(r.URL.Path, SimPath)
		if !simulated {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				next.ServeHTTP(w, r) // Reading starts no work, and a stream never ends.
				return
			}
			s.arrived.Add(1)
			defer s.served.Add(1)
			next.ServeHTTP(w, r)
			return
		}
		if name == "" {
			settingsJSON(w, 200, map[string]any{"routes": slices.Sorted(maps.Keys(routes)), "formats": simFormats})
			return
		}
		if route := routes[name]; route != nil {
			route(w, r)
			return
		}
		simFailure(w, 404, "this Host has no route "+name)
	})
}

func simFailure(w http.ResponseWriter, status int, problem string) {
	settingsJSON(w, status, map[string]string{"error": problem})
}

// simInput reads a request that changes something. A name that this Host does
// not know is an error, because leaving it out would falsify a measurement.
func simInput(w http.ResponseWriter, r *http.Request, value any) bool {
	if r.Method != http.MethodPost {
		simFailure(w, 405, "use POST")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSimInput))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(value)
	if err == nil && !errors.Is(decoder.Decode(new(any)), io.EOF) {
		err = errors.New("more than one object")
	}
	if err != nil {
		simFailure(w, 400, err.Error())
		return false
	}
	return true
}

// ---- waiting until nothing happens

// unfinished says what was still going on when the time to wait was over.
type unfinished struct {
	doing []string
	cause error
}

func (e *unfinished) Error() string {
	return "the Host is not idle: " + strings.Join(e.doing, "; ")
}
func (e *unfinished) Unwrap() error { return e.cause }

// look asks everything in the Host that can still act without holding the
// clock. What holds it is named only for the message of a failure: schedule
// deliveries, syncs, titles and background runs.
func (s *simulation) look() (work hostruntime.Work, err error) {
	host := s.host.Load()
	arrived := s.arrived.Load()
	if served := s.served.Load(); served < arrived {
		work.Busy = append(work.Busy, "a request is being answered")
	}
	hosts := []*hostruntime.NativeHost{host.native}
	for _, engine := range host.engines.all() {
		hosts = append(hosts, engine.Host)
	}
	for _, each := range hosts {
		part, err := each.Work()
		if err != nil {
			return work, err
		}
		work.Busy = append(work.Busy, part.Busy...)
		work.Waiting = append(work.Waiting, part.Waiting...)
		work.Wakes += part.Wakes
	}
	if agents := s.agents.Load(); agents != nil {
		work.Busy = append(work.Busy, agents.Engine.Work()...)
	}
	if host.channels.Working() {
		work.Busy = append(work.Busy, "a channel is being answered")
	}
	work.Wakes += arrived
	return work, nil
}

// settle returns when no turn runs or is about to. A turn that waits for the
// owner's answer is no obstacle: only the owner or time can end it. One look
// is not enough, because a chat already looked at can be woken by one that is
// looked at later. So the second must find nothing new.
func (s *simulation) settle(ctx context.Context) error {
	if err := s.saveClock(); err != nil {
		return err
	}
	var before hostruntime.Work
	quiet := false
	for {
		now, err := s.look()
		if err != nil {
			return err
		}
		if len(now.Busy) == 0 {
			if quiet && now.Wakes == before.Wakes && len(now.Waiting) == len(before.Waiting) {
				return nil
			}
			before, quiet = now, true
			continue
		}
		quiet = false
		select {
		case <-ctx.Done():
			return &unfinished{now.Busy, ctx.Err()}
		case <-time.After(time.Millisecond):
		}
	}
}

// advance moves the simulated time and waits for everything that happens on
// the way. With the time it already is, it only waits.
func (s *simulation) advance(ctx context.Context, to func(now time.Time) time.Time) error {
	select {
	case s.moving <- struct{}{}:
		defer func() { <-s.moving }()
	case <-ctx.Done():
		return &unfinished{[]string{"another request moves the time or waits"}, ctx.Err()}
	}
	err := clock.Advance(ctx, to(clock.Now()), s.settle)
	if err == nil {
		return s.saveClock()
	}
	if known := new(unfinished); ctx.Err() != nil && !errors.As(err, &known) {
		err = &unfinished{[]string{err.Error()}, err} // The clock knows who holds it.
	}
	return errors.Join(err, s.saveClock())
}

// answerWhenIdle moves the time and answers with the state that this led to.
func (s *simulation) answerWhenIdle(w http.ResponseWriter, r *http.Request, within string, to func(time.Time) time.Time) {
	limit, err := time.ParseDuration(within)
	if err != nil || limit <= 0 {
		simFailure(w, 400, "give `within`, how long to wait in real time, such as 60s")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), limit)
	defer cancel()
	err = s.advance(ctx, to)
	now := clock.Now().UTC().Format(time.RFC3339Nano)
	if err != nil {
		status := 409
		if ctx.Err() != nil {
			status = 504
		}
		slog.Warn("simulated time did not arrive", "error", err)
		settingsJSON(w, status, map[string]string{"error": err.Error(), "now": now})
		return
	}
	// That background work has stopped is told every time, because nothing
	// happens in it until someone turns it off and on again.
	if failed := s.failed(true); len(failed) > 0 {
		settingsJSON(w, 502, map[string]string{"error": strings.Join(failed, "; "), "now": now})
		return
	}
	work, err := s.look()
	if err != nil {
		simFailure(w, 409, err.Error())
		return
	}
	state := "idle"
	if len(work.Waiting) > 0 {
		state = "waiting"
	}
	settingsJSON(w, 200, map[string]any{"now": now, "state": state, "questions": openQuestions(work)})
}

// failed lists what the driver has not been told yet. Background work that has
// stopped is in it once, or always with again.
func (s *simulation) failed(again bool) []string {
	failed, err := s.failures.tell()
	if err != nil {
		failed = append(failed, err.Error())
	}
	if s.guard.broken.Load() && again {
		failed = append(failed, errSecret.Error())
	}
	stopped := ""
	if background := s.host.Load().background.service.Status(); background.Phase == "error" || background.Phase == "waiting-for-model" {
		stopped = "background work has stopped: " + background.Error
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if stopped != "" && (again || stopped != s.toldStopped) {
		failed = append(failed, stopped)
	}
	s.toldStopped = stopped
	return failed
}

// failuresHTTP is for a driver that is about to leave: it waits like idle, and
// tells only what it has not told before.
func (s *simulation) failuresHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		simFailure(w, 405, "use GET")
		return
	}
	limit, err := time.ParseDuration(r.URL.Query().Get("within"))
	if err != nil || limit < 0 {
		simFailure(w, 400, "give `within`, how long to wait in real time, such as 60s")
		return
	}
	unfinished := ""
	if limit > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), limit)
		defer cancel()
		if err := s.advance(ctx, func(now time.Time) time.Time { return now }); err != nil {
			unfinished = err.Error()
		}
	}
	failed := s.failed(false)
	if unfinished != "" {
		failed = append(failed, unfinished)
	}
	settingsJSON(w, 200, map[string]any{"failures": append([]string{}, failed...)})
}

func openQuestions(work hostruntime.Work) []hostruntime.WaitingQuestion {
	return append([]hostruntime.WaitingQuestion{}, work.Waiting...) // An empty list, not null.
}

func (s *simulation) idleHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		simFailure(w, 405, "use GET")
		return
	}
	s.answerWhenIdle(w, r, r.URL.Query().Get("within"), func(now time.Time) time.Time { return now })
}

// clockHTTP moves the time to a later one, or tells it and which questions wait
// for the owner at this moment.
func (s *simulation) clockHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		work, err := s.look()
		if err != nil {
			simFailure(w, 409, err.Error())
			return
		}
		settingsJSON(w, 200, map[string]any{"now": clock.Now().UTC().Format(time.RFC3339Nano), "questions": openQuestions(work)})
		return
	}
	var input struct {
		To     time.Time `json:"to"`
		Within string    `json:"within"`
	}
	if simInput(w, r, &input) {
		s.answerWhenIdle(w, r, input.Within, func(time.Time) time.Time { return input.To })
	}
}

// ---- what the Host is given

// contextHTTP hands the model a text for the next turn of a chat, next to what
// Kami itself tells it about the moment. The text replaces one that waits, and
// a restart does not lose it.
func (s *simulation) contextHTTP(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Chat string `json:"chat"`
		Name string `json:"name"`
		Text string `json:"text"`
	}
	if !simInput(w, r, &input) {
		return
	}
	if input.Name == "" || input.Text == "" {
		simFailure(w, 400, "give the `name` of the section and its `text`")
		return
	}
	header, err := findHostSession(r.Context(), s.where.data, input.Chat)
	if err != nil || !readableHostSession(header) {
		simFailure(w, 404, "there is no chat "+input.Chat)
		return
	}
	if err := s.hand(input.Chat, input.Name, input.Text); err != nil {
		simFailure(w, 500, err.Error())
		return
	}
	settingsJSON(w, 200, map[string]string{"chat": input.Chat})
}

// itemsHTTP puts mail and calendar entries where a sync of the owner's account
// would have put them.
func (s *simulation) itemsHTTP(w http.ResponseWriter, r *http.Request) {
	var input simItems
	if !simInput(w, r, &input) {
		return
	}
	id, err := s.host.Load().connectors.AddSimulated(input.account())
	if err != nil {
		simFailure(w, 400, err.Error())
		return
	}
	settingsJSON(w, 200, map[string]string{"connection": id})
}

// chatsHTTP writes a conversation that took place earlier.
func (s *simulation) chatsHTTP(w http.ResponseWriter, r *http.Request) {
	var input simChat
	if !simInput(w, r, &input) {
		return
	}
	host := s.host.Load()
	switch {
	case input.Main && input.ID != "", input.Main && input.Title != "":
		simFailure(w, 400, "the main chat has its own id and title")
		return
	case input.Main:
		input.ID = host.account.Snapshot().MainSessionID
	case input.ID == "":
		input.ID = uuid.NewString()
	case uuid.Validate(input.ID) != nil:
		simFailure(w, 400, "a chat id is a UUID")
		return
	}
	if err := input.write(r.Context(), *host); err != nil {
		status := 400
		if errors.Is(err, errChatExists) {
			status = 409
		}
		simFailure(w, status, fmt.Sprintf("write chat %s: %v", input.ID, err))
		return
	}
	settingsJSON(w, 201, map[string]string{"chat": input.ID})
}
