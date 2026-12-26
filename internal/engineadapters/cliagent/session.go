package cliagent

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"kami/enginebridge"
	"kami/harness/clock"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
)

type eviction struct{ done chan struct{} }

type session struct {
	retiring    atomic.Bool
	evictions   chan eviction
	engine      *Engine
	ref         enginebridge.SessionRef
	mu          sync.Mutex
	data        projection
	diskErr     error
	deleted     bool
	noticeWake  chan struct{}
	noticeDone  chan struct{}
	wake        chan struct{}
	done        chan struct{}
	life        context.Context
	end         context.CancelFunc
	conn        *cliagents.Connection
	ticket      *ticket
	recover     bool
	turnLive    bool
	currentTurn string
	abort       context.CancelFunc // ends the step that waits for a CLI; see unlocked
	pendingEnd  *driver.Event
	rest        bool // close the CLI once the turn has ended; see Rest
	subscribers map[string]map[chan enginebridge.LiveEvent]struct{}

	// While something is forgotten; see forget.go.
	forgets     []func(string) bool
	detached    chan struct{}
	tools       map[string]bool // that run now
	atTool      bool            // the turn has come to a tool, so another request would follow
	disposing   sync.Mutex      // taken before mu
	nextDispose time.Time
}

var _ enginebridge.Session = (*session)(nil)
var _ enginebridge.BoundarySession = (*session)(nil)

func (e *Engine) newSession(id string) *session {
	s := &session{
		engine: e,
		ref:    enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: id},
		wake:   make(chan struct{}, 1), noticeWake: make(chan struct{}, 1),
		noticeDone: make(chan struct{}), done: make(chan struct{}),
		evictions:   make(chan eviction, 1),
		subscribers: map[string]map[chan enginebridge.LiveEvent]struct{}{},
	}
	s.life, s.end = context.WithCancel(e.life)
	return s
}
func (s *session) Ref() enginebridge.SessionRef { return s.ref }
func (s *session) nudge() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
	select {
	case s.noticeWake <- struct{}{}:
	default:
	}
}
func (s *session) find(ref enginebridge.RunRef) (*run, error) {
	if s.deleted || ref.Session != s.ref {
		return nil, enginebridge.NewError("invalid_input", "run belongs to another session")
	}
	for _, r := range s.data.Runs {
		if r.ID == ref.Handle {
			return r, nil
		}
	}
	return nil, enginebridge.NewError("run_unavailable", "CLI run is unavailable")
}
func (s *session) runRef(r *run) enginebridge.RunRef {
	return enginebridge.RunRef{Session: s.ref, Handle: r.ID}
}

// unlocked runs a step that can wait for a CLI to start or answer. Stops, messages and
// reads go on meanwhile, so the caller has to look again at what it knew before. The step
// is given up when a stop leaves nothing that needs it.
func (s *session) unlocked(step func(context.Context) error) error {
	if !s.wanted() {
		return context.Canceled
	}
	ctx, cancel := context.WithCancel(s.life)
	defer cancel()
	s.abort = cancel
	s.mu.Unlock()
	err := step(ctx)
	s.mu.Lock()
	s.abort = nil
	return err
}

// wanted tells whether there is a run that nobody asked to stop.
func (s *session) wanted() bool { return s.unfinished() != nil }

// unfinished is the first run that goes on.
func (s *session) unfinished() *run {
	for _, r := range s.data.Runs {
		if !r.State.Terminal() && !r.Cancelled {
			return r
		}
	}
	return nil
}
func (s *session) UpdateContext(ctx context.Context, c enginebridge.SessionContext) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleted {
		return enginebridge.NewError(driver.SessionMissing, "CLI session was deleted")
	}
	if s.data.Context == c.Text {
		return nil
	}
	s.data.Context = c.Text
	s.data.Options.Context = c
	s.data.ContextPending = s.data.SessionID != ""
	return s.save("context", true)
}
func (s *session) admit(ctx context.Context, in enginebridge.Input, steer bool) (enginebridge.RunRef, error) {
	if err := ctx.Err(); err != nil {
		return enginebridge.RunRef{}, rejected(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.admitLocked(ctx, in, steer)
}

func (s *session) admitLocked(ctx context.Context, in enginebridge.Input, steer bool) (enginebridge.RunRef, error) {
	return s.admitFrom(ctx, in, steer, nil)
}

// admitFrom also takes the message of another agent, which has an id already.
func (s *session) admitFrom(ctx context.Context, in enginebridge.Input, steer bool, relay *Relay) (enginebridge.RunRef, error) {
	if s.deleted || s.engine.stopping() {
		return enginebridge.RunRef{}, rejected(enginebridge.NewError(driver.Unavailable, "CLI engine is shutting down"))
	}
	message, err := s.encode(ctx, in)
	if err != nil {
		return enginebridge.RunRef{}, rejected(err)
	}
	var peer *Peer
	if relay != nil {
		message.ID, peer = relay.ID, newPeer(relay, s.ref.Handle)
	}
	r := &run{Peer: peer, Source: sourceOf(in), ID: message.ID, Order: s.engine.serial.Add(1), At: clock.Now(), Message: message, Steer: steer, State: enginebridge.RunState{Admission: "accepted", Context: "pending", Execution: "queued"}}
	s.data.Runs = append(s.data.Runs, r)
	if err = s.save("written", true); err != nil {
		s.data.Runs = s.data.Runs[:len(s.data.Runs)-1]
		return enginebridge.RunRef{}, rejected(err)
	}
	s.schedule()
	s.nudge()
	return s.runRef(r), nil
}
func (s *session) Submit(ctx context.Context, in enginebridge.Input) (enginebridge.RunRef, error) {
	return s.admit(ctx, in, false)
}
func (s *session) Deliver(ctx context.Context, in enginebridge.Input) (enginebridge.DeliveryRef, error) {
	r, err := s.admit(ctx, in, true)
	return enginebridge.DeliveryRef{Session: r.Session, Handle: r.Handle}, err
}
func (s *session) Inspect(ctx context.Context, ref enginebridge.RunRef) (enginebridge.RunState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.find(ref)
	if err != nil {
		return enginebridge.RunState{}, err
	}
	return copyJSON(r.State), nil
}
func (s *session) InspectDelivery(ctx context.Context, d enginebridge.DeliveryRef) (enginebridge.DeliveryState, error) {
	r := enginebridge.RunRef{Session: d.Session, Handle: d.Handle}
	st, err := s.Inspect(ctx, r)
	out := enginebridge.DeliveryState{Admission: st.Admission, Context: st.Context, Execution: st.Execution}
	if st.Context == "applied" {
		out.Run = &r
	}
	return out, err
}
func (s *session) Result(ctx context.Context, ref enginebridge.RunRef) (enginebridge.FinalOutput, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.find(ref)
	if err != nil {
		return enginebridge.FinalOutput{}, err
	}
	if !r.State.ResultAvailable {
		if r.State.Failure != nil {
			return enginebridge.FinalOutput{}, copyJSON(r.State.Failure)
		}
		return enginebridge.FinalOutput{}, enginebridge.NewError("result_unavailable", "CLI result is not ready")
	}
	return copyJSON(r.Output), nil
}
func (s *session) CancelDelivery(ctx context.Context, d enginebridge.DeliveryRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.find(enginebridge.RunRef{Session: d.Session, Handle: d.Handle})
	if err != nil {
		return err
	}
	if r.Sent {
		return enginebridge.NewError("already_sent", "the message has already been sent")
	}
	if r.State.Terminal() {
		return nil
	}
	s.finish(r, "cancelled", nil)
	if s.abort != nil && !s.wanted() {
		s.abort()
	}
	s.nudge()
	return s.save("delivery.cancelled", true)
}
func (s *session) Cancel(ctx context.Context, ref enginebridge.RunRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.find(ref)
	if err != nil {
		return err
	}
	if r.State.Terminal() {
		return nil
	}
	r.Cancelled = true
	// Pending corrections and question answers belong to the stopped turn too. Before
	// this message was sent there is no turn, and the others still need the CLI.
	// Ordinary queued submissions can still start a later task in this session.
	for _, pending := range s.data.Runs {
		if r.Sent && pending != r && pending.continues() && !pending.Sent && !pending.State.Terminal() {
			pending.Cancelled = true
			s.finish(pending, "cancelled", nil)
		}
	}
	s.data.Questions = nil
	for i, n := range s.data.Notices {
		if n.Notice.Question != nil {
			s.data.Notices[i].Accepted = true
		}
	}
	// Without a process there is no turn to interrupt either.
	if !r.Sent || s.conn == nil {
		s.finish(r, "cancelled", nil)
	}
	if s.abort != nil && !s.wanted() {
		s.abort()
	}
	if err = s.save("stop.requested", true); err != nil {
		return err
	}
	s.nudge()
	return nil
}
func (s *session) Subscribe(ctx context.Context, ref enginebridge.RunRef) (enginebridge.Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.find(ref)
	if err != nil {
		return enginebridge.Subscription{}, err
	}
	if s.life.Err() != nil {
		// Nobody would close the channel any more.
		return enginebridge.Subscription{}, enginebridge.NewError(driver.Unavailable, "CLI session is stopping")
	}
	ch := make(chan enginebridge.LiveEvent, 256)
	if r.State.Terminal() {
		close(ch)
		return enginebridge.Subscription{Events: ch, Cancel: func() {}}, nil
	}
	if s.subscribers[r.ID] == nil {
		s.subscribers[r.ID] = map[chan enginebridge.LiveEvent]struct{}{}
	}
	s.subscribers[r.ID][ch] = struct{}{}
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if _, ok := s.subscribers[r.ID][ch]; ok {
				delete(s.subscribers[r.ID], ch)
				close(ch)
			}
		})
	}
	stop := context.AfterFunc(ctx, cancel)
	return enginebridge.Subscription{Events: ch, Cancel: func() { stop(); cancel() }}, nil
}
func (s *session) broadcast(id string, v enginebridge.LiveEvent) {
	for ch := range s.subscribers[id] {
		select {
		case ch <- v:
		default:
		}
	}
}
func (s *session) closeSubscribers(id string) {
	for ch := range s.subscribers[id] {
		close(ch)
	}
	delete(s.subscribers, id)
}
func (s *session) PendingInteractions(ctx context.Context, ref enginebridge.RunRef) ([]enginebridge.Interaction, error) {
	return nil, enginebridge.NewError("unsupported", "CLI questions are delivered through Kami tools")
}
func (s *session) questions(ctx context.Context, ref enginebridge.RunRef) ([]enginebridge.Interaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.find(ref); err != nil {
		return nil, err
	}
	out := []enginebridge.Interaction{}
	for _, q := range s.data.Questions {
		out = append(out, copyJSON(q))
	}
	return out, nil
}
func (s *session) Answer(ctx context.Context, ref enginebridge.RunRef, a enginebridge.InteractionAnswer) error {
	return enginebridge.NewError("unsupported", "CLI questions are answered through Kami tools")
}
func (s *session) answer(ctx context.Context, ref enginebridge.RunRef, a enginebridge.InteractionAnswer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.find(ref)
	if err != nil {
		return err
	}
	if r.Cancelled || r.State.Terminal() {
		return enginebridge.NewError("invalid_input", "run has ended")
	}
	question, ok := s.data.Questions[a.ID]
	if !ok {
		return enginebridge.NewError("invalid_input", "question is no longer open")
	}
	// One journal row admits the answer and closes its question. The loop cannot
	// settle an answered turn while still seeing the question as open.
	delete(s.data.Questions, a.ID)
	if _, err = s.admitLocked(ctx, inputAnswer(a), true); err != nil {
		s.data.Questions[a.ID] = question
		return err
	}
	return nil
}
func (s *session) firstOrder() uint64 {
	for _, r := range s.data.Runs {
		if !r.State.Terminal() {
			return r.Order
		}
	}
	return ^uint64(0)
}
func (s *session) schedule() {
	if s.ticket != nil || s.turnLive || s.deleted {
		return
	}
	for _, r := range s.data.Runs {
		if !r.State.Terminal() && (s.recover || r.State.Execution == "queued") {
			s.ticket = s.engine.enqueue(s, r.Order)
			return
		}
	}
}
func (s *session) release() { s.engine.release(s.ticket); s.ticket = nil }
func (s *session) loop() {
	defer close(s.done)
	s.mu.Lock()
	s.disposeLater()
	s.mu.Unlock()
	timer := clock.NewTimer(time.Minute)
	defer timer.Stop()
	// Drivers report background work immediately after turn completion. Coalesce
	// that ordered event batch before publishing the terminal result.
	settle := time.NewTimer(time.Hour)
	settle.Stop()
	defer settle.Stop()
	var settling <-chan time.Time
	for {
		var events <-chan driver.Event
		var grant <-chan struct{}
		s.mu.Lock()
		if s.conn != nil {
			events = s.conn.Events()
		}
		if s.ticket != nil && !s.turnLive {
			grant = s.ticket.grant
		}
		s.mu.Unlock()
		select {
		case <-s.life.Done():
			s.shutdown()
			return
		case <-settling:
			s.mu.Lock()
			if s.pendingEnd != nil {
				ev := *s.pendingEnd
				s.pendingEnd = nil
				s.endTurn(ev)
			}
			s.mu.Unlock()
			settling = nil
		case request := <-s.evictions:
			s.mu.Lock()
			s.evict()
			s.mu.Unlock()
			close(request.done)
		case <-s.wake:
		case <-grant:
		case ev, ok := <-events:
			s.mu.Lock()
			if ok {
				s.event(ev)
			} else {
				s.lost(nil)
			}
			s.mu.Unlock()
		case <-timer.C:
			s.mu.Lock()
			s.quiet()
			s.disposeLater()
			s.mu.Unlock()
			timer.Reset(time.Minute)
		}
		s.mu.Lock()
		// Drain the driver's ordered events before sending another message.
		if s.conn != nil {
		drain:
			for {
				select {
				case ev, ok := <-s.conn.Events():
					if !ok {
						s.lost(nil)
						break drain
					}
					s.event(ev)
					if s.conn == nil {
						break drain
					}
				default:
					break drain
				}
			}
		}
		if s.pendingEnd != nil && settling == nil {
			settle.Reset(10 * time.Millisecond)
			settling = settle.C
		}
		s.drive()
		s.mu.Unlock()
	}
}
func (s *session) shutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Shutdown = true
	_ = s.save("shutdown", true)
	if s.conn != nil {
		_ = s.conn.Interrupt(context.Background())
	}
	s.closeConnection()
	s.release()
	for id := range s.subscribers {
		s.closeSubscribers(id)
	}
}

// stopRuns ends the runs that somebody asked to stop, with all that shared their turn.
func (s *session) stopRuns() {
	for _, r := range s.data.Runs {
		if !r.Cancelled || r.State.Terminal() {
			continue
		}
		if r.Sent && s.conn != nil {
			_ = s.conn.Interrupt(s.life)
			for _, joined := range s.data.Runs {
				if !joined.State.Terminal() && joined.Sent && (joined.Turn == r.Turn || joined.Turn == "") {
					joined.Cancelled = true
					s.finish(joined, "cancelled", nil)
				}
			}
		}
		s.finish(r, "cancelled", nil)
		_ = s.save("cancelled", true)
	}
}

// leaveStopped closes a CLI that was stopped while its background commands ran, if nobody
// comes back to it. Closing it ends the commands too.
func (s *session) leaveStopped() {
	if !s.data.OneOff || s.conn == nil || s.turnLive || s.data.Background == 0 || len(s.data.Runs) == 0 || s.wanted() ||
		s.data.Runs[len(s.data.Runs)-1].State.Execution != "cancelled" {
		return
	}
	s.data.Background = 0
	s.closeConnection()
	_ = s.save("background.stopped", true)
}
func (s *session) drive() {
	if s.deleted || s.diskErr != nil || s.life.Err() != nil || s.retiring.Load() {
		return
	}
	s.stopRuns()
	if s.pendingEnd != nil {
		return
	}
	s.leaveStopped()
	if s.resting() {
		return
	}
	if s.data.Forgetting && !s.detach() {
		return // Nothing new goes into the old conversation.
	}
	if !s.turnLive {
		s.schedule()
	}
	if s.ticket != nil && !s.turnLive {
		select {
		case <-s.ticket.grant:
		default:
			return
		}
	}
	if s.recover {
		err := s.restore()
		if s.data.Forgetting {
			s.nudge()
			return
		}
		if err != nil {
			if s.life.Err() != nil {
				return
			}
			s.stopRuns()
			s.failActive(safeFailure(err))
		}
		s.recover = false
	}
	unused := false // an open process that got no message
	for _, r := range s.data.Runs {
		if s.data.Forgetting {
			break // It came while the message before was being sent.
		}
		if r.State.Terminal() || r.Sent {
			continue
		}
		if s.turnLive && !r.Steer {
			continue
		}
		if !s.turnLive && s.ticket == nil {
			break
		}
		if s.data.Handover && !s.turnLive {
			s.data.Handover = false
			s.handover(r, afterForgetting)
			if err := s.save("forgotten.handover", true); err != nil {
				return
			}
		}
		err := s.open(r)
		if s.data.Forgetting { // It came while the CLI was starting with the old conversation.
			s.nudge()
			return
		}
		if s.life.Err() == nil && !r.State.Terminal() && enginebridge.Code(err) == driver.SessionMissing {
			s.data.SessionID = ""
			s.handover(r, "The earlier CLI session could not be found.")
			if err = s.save("session.missing", true); err != nil {
				return
			}
			err = s.open(r)
		}
		if s.life.Err() != nil {
			return
		}
		if r.State.Terminal() { // Stopped while the CLI was starting.
			unused = true
			continue
		}
		if err != nil {
			s.finish(r, "failed", safeFailure(err))
			if !s.turnLive && r.continues() {
				s.failWaiting(safeFailure(err))
			}
			_ = s.save("failed", true)
			s.release()
			break
		}
		// Queued messages can be cancelled. Consume updated instructions only
		// with the message that is actually being sent, in the same journal row.
		if s.data.ContextPending {
			r.Message.Text = "Updated instructions from Kami:\n" + s.data.Context + "\n\n" + r.Message.Text
			s.data.ContextPending = false
		}
		r.Sent = true
		r.State.Execution = "running"
		r.Turn = ""
		s.data.Transcript = append(s.data.Transcript, r.writer()+": "+r.Message.Text)
		if err := s.save("sending", true); err != nil {
			return
		}
		s.engine.poolState(s.ref.Handle, s.conn, false, s.data.Background)
		conn, message, joins := s.conn, r.Message, s.turnLive
		s.turnLive = true
		if !joins && s.engine.Began != nil {
			s.engine.Began(s.ref)
		}
		// A CLI that had nothing to do has closed its process, and starts another one now.
		err = s.unlocked(func(ctx context.Context) error {
			if joins {
				return conn.Steer(ctx, message)
			}
			return conn.Send(ctx, message)
		})
		if s.life.Err() != nil {
			return
		}
		if err != nil { // It was not sent, and no event will tell of it.
			if !joins {
				s.turnLive, unused = false, true
			}
			if r.Cancelled {
				s.finish(r, "cancelled", nil)
			} else {
				s.finish(r, "failed", safeFailure(err))
				if !joins && r.continues() {
					s.failWaiting(safeFailure(err))
				}
			}
			_ = s.save("send.failed", true)
		}
		s.stopRuns()
		if !r.Steer {
			break
		}
	}
	if !s.turnLive {
		if unused && s.conn != nil {
			s.engine.poolState(s.ref.Handle, s.conn, true, s.data.Background)
			if s.data.OneOff && s.data.Background == 0 && !s.wanted() {
				s.closeConnection()
			}
		}
		s.release()
		s.schedule()
	}
}
func (s *session) open(r *run) error {
	if s.conn != nil {
		return nil
	}
	if s.data.Picked == nil {
		request := s.data.Choice
		request.Tried = r.Tried
		p, err := s.pick(request)
		if err != nil {
			return err
		}
		s.data.Picked = &p
		if err = s.save("chosen", true); err != nil {
			return err
		}
	}
	variables := []string{}
	for name, value := range s.data.Options.Environment {
		variables = append(variables, name+"="+value)
	}
	o := cliagents.OpenSession{ID: s.ref.Handle, Token: s.data.Token, SessionID: s.data.SessionID, Workspace: s.data.Options.Workspace, Context: s.data.Context, Effort: s.data.Effort, Picked: *s.data.Picked, AlsoWrite: s.data.AlsoWrite, Variables: variables, Channel: s.data.Channel, ReadOnly: s.data.ReadOnly}
	if s.engine.Tools != nil {
		o.Tools = s.engine.Tools(s.ref, s.data.Token)
	}
	var conn *cliagents.Connection
	err := s.unlocked(func(ctx context.Context) error {
		err := s.engine.reserve(ctx, s)
		if err != nil {
			return err
		}
		if conn, err = s.engine.Backend.Open(ctx, o); err != nil {
			s.engine.unreserve(s.ref.Handle)
		}
		return err
	})
	if err != nil {
		return err
	}
	s.conn = conn
	s.keep(conn.SessionID())
	if s.data.Forgetting {
		return nil // The caller sees it too, and does not send.
	}
	s.data.SessionID = conn.SessionID()
	if s.data.Context != o.Context {
		s.data.ContextPending = true // It changed while the CLI was starting with the old one.
	}
	s.engine.poolState(s.ref.Handle, conn, false, s.data.Background)
	return s.save("session.opened", true)
}

// pick can ask the CLIs for their quota first.
func (s *session) pick(request cliagents.Request) (picked cliagents.Picked, err error) {
	err = s.unlocked(func(ctx context.Context) (err error) {
		picked, err = s.engine.Backend.Pick(ctx, request)
		return err
	})
	return picked, err
}
func (s *session) failActive(f *enginebridge.Error) {
	s.closeConnection() // First, so that whoever sees the failure finds the slots free.
	for _, r := range s.data.Runs {
		if !r.State.Terminal() && (r.Sent || r.State.Execution != "queued") {
			s.finish(r, "failed", f)
		}
	}
	s.turnLive = false
	s.release()
	_ = s.save("failed", true)
}

// A failed continuation cannot start the turn that would settle its waiting task.
func (s *session) failWaiting(f *enginebridge.Error) {
	for _, r := range s.data.Runs {
		if r.Sent && r.State.Execution == "waiting" {
			s.finish(r, "failed", f)
		}
	}
}

func (s *session) evict() {
	defer s.retiring.Store(false)
	s.tools = nil
	background := s.data.Background
	s.closeConnection()
	if background == 0 {
		return
	}
	s.data.Background = 0
	text := "Background commands stopped to make room for another CLI process."
	for _, r := range s.data.Runs {
		if r.State.Execution == "waiting" && !s.pausedByTask() {
			r.Note = text
			s.finish(r, "completed", nil)
		}
	}
	s.backgroundStopped(text)
	_ = s.save("background.stopped", true)
}

// backgroundStopped tells the chat about commands whose turn has already ended.
func (s *session) backgroundStopped(text string) {
	if len(s.data.Runs) == 0 {
		return
	}
	last := s.data.Runs[len(s.data.Runs)-1]
	s.data.Notices = append(s.data.Notices, noticeState{Notice: Notice{ID: "task:" + last.ID + ":background-stopped", Session: s.ref, Run: s.runRef(last), Output: &enginebridge.FinalOutput{ID: last.Turn, Content: []enginebridge.ContentBlock{{Type: "text", Text: text}}}}})
}
