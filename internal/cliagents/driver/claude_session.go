package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// claudeSession is a conversation. It has at most one process, and none while there is
// nothing to do.
type claudeSession struct {
	options Options
	times   claudeTimes
	events  *Events
	life    context.Context // ends with Close
	end     context.CancelFunc
	// door is held by whoever starts or ends a process or sends a message, so that no
	// message goes to a process that is about to be closed.
	door   chan struct{}
	closed chan struct{}
	left   error // from Close

	mu      sync.Mutex
	id      string
	opened  bool
	begun   bool            // Claude has the conversation, so it must not begin another one
	known   map[string]bool // messages that are in it
	account string
	secrets secrets
	models  int // that Claude offered
	process *claudeProcess
	closing bool
	lost    *failed // the end of a process in the middle of its work, and of this session
}

// claudeProcess is one process of a session. The session's mutex guards its fields.
type claudeProcess struct {
	*Process
	session *claudeSession
	lease   Lease
	read    chan struct{} // closed when all it wrote has been dealt with
	changed chan struct{} // holds something after each line
	timer   *time.Timer

	record *claudeRecord // used only by launch and then by follow

	answers    map[string]chan claudeAnswer // to requests that somebody waits for
	interrupts map[string]bool              // requests whose answers name what was withdrawn
	refusal    string                       // why it did not start, in its own words

	turn       *claudeTurn
	waiting    []*claudeWaiting
	withdrawn  map[string]bool // it would take these for messages that it has had
	background int
	heard      time.Time
	noted      bool // that Kami's tools are missing
	retired    bool // closed because it had nothing to do
	ended      bool
	unreadable string // a whole line that made no sense
	endedFor   string // why Kami ended it, if it did
}

type claudeTurn struct {
	id          string
	interrupted bool // Kami asked for its end
	said        bool
	context     int64             // tokens in the last request and its answer
	tools       map[string]string // names, by the ids of calls
	complaint   claudeLine        // the last message that Claude Code wrote in the model's place
}

// claudeWaiting is a message that was sent and is not proven to be in the conversation.
type claudeWaiting struct {
	id          string
	repeated    bool // Claude has repeated it, but perhaps not recorded it yet
	started     bool
	recorded    bool
	sought      bool // in vain, though Claude had the time to record it
	missing     bool // from the record of a process that had begun with it and is gone
	interrupted bool // Kami asked for the end of all that was sent up to here
}

// claudeTimes are how long a process must have been silent.
type claudeTimes struct {
	rest time.Duration // before it is closed because it has nothing to do
	// settling is the same for one that has to be replaced now. When a command in the
	// background ends, Claude says so a moment before it starts the turn about it.
	settling time.Duration
}

func openClaude(ctx context.Context, o Options, times claudeTimes) (*claudeSession, error) {
	s := &claudeSession{options: o, times: times, events: NewEvents(), door: make(chan struct{}, 1), closed: make(chan struct{}),
		id: o.SessionID, begun: o.SessionID != "", known: map[string]bool{}}
	if s.id == "" {
		s.id = uuid.NewString()
	}
	s.life, s.end = context.WithCancel(context.Background())
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	err := s.start(ctx)
	s.leave()
	if err != nil {
		s.end()
		s.events.Drop()
		return nil, err
	}
	return s, nil
}

func (s *claudeSession) enter(ctx context.Context) error {
	select {
	case s.door <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *claudeSession) leave() { <-s.door }

func (s *claudeSession) SessionID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.id
}

func (s *claudeSession) Events() <-chan Event { return s.events.Out() }

// tell reports an event. Callers hold the mutex, so events keep their order.
func (s *claudeSession) tell(event Event) { s.events.Add(s.secrets.hideIn(event)) }

func (s *claudeSession) History(context.Context) ([]Turn, error) {
	s.mu.Lock()
	account, id, hidden := s.account, s.id, s.secrets
	s.mu.Unlock()
	record, err := readClaudeRecord(account, id)
	if err != nil {
		return nil, err
	}
	for at := range record.turns {
		record.turns[at].Final = hidden.hide(record.turns[at].Final)
	}
	return record.turns, nil
}

// start starts a process and waits until it can take messages. The caller holds the door.
func (s *claudeSession) start(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, claudeStart)
	defer cancel()
	defer context.AfterFunc(s.life, cancel)()

	lease, err := s.options.Process(ctx)
	if err != nil {
		return err
	}
	env := lease.Environment
	p, id, err := s.launch(lease)
	if err != nil {
		lease.done()
		return err
	}
	go p.follow(p.listen())
	var ready struct{ Models []json.RawMessage }
	err = p.ask(ctx, `{"subtype":"initialize"}`, &ready)
	if err == nil {
		s.mu.Lock()
		s.models = len(ready.Models)
		if p.ended || s.closing {
			err = errors.New("Claude Code ended")
		} else {
			if !s.opened || s.id != id {
				s.opened, s.id = true, id
				s.tell(Event{Kind: SessionOpened, Text: id})
			}
			s.process = p
			p.settle()
		}
		s.mu.Unlock()
	}
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	left := p.Stop(nil)
	<-p.read
	return errors.Join(p.whyNot(err, secretsOf(env)), left)
}

func (s *claudeSession) launch(lease Lease) (*claudeProcess, string, error) {
	env := toolEnvironment(lease.Environment, s.options.Tools)
	s.mu.Lock()
	id, begun := s.id, s.begun
	s.account, s.secrets = env.Private, secretsOf(env)
	s.mu.Unlock()
	record, err := readClaudeRecord(env.Private, id)
	if err != nil {
		return nil, "", fmt.Errorf("read Claude's record of the conversation: %w", err)
	}
	resume := len(record.turns) > 0
	if begun && !resume {
		return nil, "", fail(SessionMissing, "Claude Code has no conversation "+id, nil)
	}
	if record.found && !resume {
		// It was killed before the first message was in the conversation. It can neither
		// resume this id nor begin with it.
		id = uuid.NewString()
		record.session = id
	}
	arguments, err := claudeArguments(s.options, env, id, resume)
	if err != nil {
		return nil, "", err
	}
	s.mu.Lock()
	maps.Copy(s.known, record.ids)
	s.mu.Unlock()
	process, err := Start(env, s.options.Workspace, arguments...)
	if err != nil {
		return nil, "", err
	}
	return &claudeProcess{Process: process, session: s, lease: lease, record: record, read: make(chan struct{}), changed: make(chan struct{}, 1),
		answers: map[string]chan claudeAnswer{}, interrupts: map[string]bool{}, withdrawn: map[string]bool{}, heard: time.Now()}, id, nil
}

// whyNot explains why a process did not start.
func (p *claudeProcess) whyNot(err error, hidden secrets) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fail(Unavailable, hidden.hide(strings.TrimSpace("Claude Code did not start in time. "+p.Stderr())), err)
	}
	if errors.As(err, new(failed)) {
		return err
	}
	exit := hidden.hideInExit(p.Exit())
	said := p.refusal
	if said == "" {
		said = exit.Error()
	}
	code := Unavailable
	switch {
	case strings.Contains(said, "No conversation found"):
		code = SessionMissing
	case exit.Signal == "" && (strings.Contains(said, "unknown option") || strings.Contains(said, "unknown command") || p.unreadable != ""):
		code = ProtocolError
	}
	return fail(code, hidden.hide(said), exit)
}

// Send gives Claude a message. If a turn is running, it joins that turn, and otherwise
// it starts one. Claude decides which, so a message that comes just as a turn ends is
// not lost and does not have to be sent again.
func (s *claudeSession) Send(ctx context.Context, m Message) error {
	line, err := claudeMessage(m)
	if err != nil {
		return err
	}
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.leave()
	waiting := &claudeWaiting{id: m.ID}
	p, err := s.admit(ctx, waiting)
	if err != nil {
		return err
	}
	err = p.WriteLine(ctx, line)
	if err == nil {
		return nil
	}
	if err == ctx.Err() {
		// Nothing of it was written.
		s.mu.Lock()
		defer s.mu.Unlock()
		if at := slices.Index(p.waiting, waiting); at >= 0 {
			p.waiting = slices.Delete(p.waiting, at, at+1)
			p.settle()
			return err
		}
		return nil // The process ended first, and an event has told what became of it.
	}
	// It ended, or it has half a line and can take no more. What became of the message
	// is known once it has gone.
	s.mu.Lock()
	p.endedFor = "it did not take a message"
	s.mu.Unlock()
	go func() { _ = p.Stop(nil) }()
	return nil
}

// Steer is the same as Send for Claude.
func (s *claudeSession) Steer(ctx context.Context, m Message) error { return s.Send(ctx, m) }

// admit finds or starts the process for a message and has it wait for the message.
func (s *claudeSession) admit(ctx context.Context, m *claudeWaiting) (*claudeProcess, error) {
	for started := 0; ; {
		s.mu.Lock()
		p := s.process
		var err error
		switch {
		case s.closing:
			err = errors.New("the session is closed")
		case s.lost != nil:
			err = *s.lost
		case s.known[m.id] || p != nil && slices.ContainsFunc(p.waiting, func(w *claudeWaiting) bool { return w.id == m.id }):
			err = fmt.Errorf("message %s was sent already", m.id)
		}
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		idle := p != nil && p.idle()
		again := p != nil && p.withdrawn[m.id]
		var unsettled time.Duration
		if p != nil {
			unsettled = s.times.settling - time.Since(p.heard)
		}
		s.mu.Unlock()
		if again && !idle {
			return nil, fmt.Errorf("message %s was withdrawn, and Claude Code would take it for one it has had; send it under a new id", m.id)
		}
		if again && unsettled > 0 {
			select {
			case <-time.After(unsettled):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			continue
		}
		if again || idle && unsettled <= 0 && p.lease.outdated() {
			if err := p.retire(); err != nil {
				return nil, err
			}
			continue
		}
		if p == nil {
			if started++; started > 3 {
				return nil, fail(Crashed, "Claude Code ends each time as soon as it has started", nil)
			}
			if err := s.start(ctx); err != nil {
				return nil, err
			}
			continue
		}
		s.mu.Lock()
		if !p.ended {
			p.waiting = append(p.waiting, m)
			p.settle()
			s.mu.Unlock()
			return p, nil
		}
		s.mu.Unlock()
		<-p.read
	}
}

func (s *claudeSession) Interrupt(ctx context.Context) error {
	s.mu.Lock()
	p := s.process
	if p == nil || p.ended || p.turn == nil && len(p.waiting) == 0 {
		s.mu.Unlock()
		return nil
	}
	id := uuid.NewString()
	p.interrupts[id] = true
	p.interrupted()
	for _, waiting := range p.waiting {
		waiting.interrupted = true
	}
	s.mu.Unlock()
	return p.WriteLine(ctx, claudeRequest(id, `{"subtype":"interrupt","cancel_queued":true}`))
}

// interrupted notes that the end of the running turn is Kami's wish.
func (p *claudeProcess) interrupted() {
	if p.turn != nil {
		p.turn.interrupted = true
	}
}

func (s *claudeSession) Close() error {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		<-s.closed
		return s.left
	}
	s.closing = true
	p := s.process
	s.mu.Unlock()
	s.end()
	if p != nil {
		s.left = p.Stop(p.windDown)
		<-p.read
	}
	_ = s.enter(context.Background()) // Now nobody starts another one.
	defer s.leave()
	s.mu.Lock()
	if s.lost == nil {
		s.tell(Event{Kind: Exited})
	}
	s.mu.Unlock()
	s.events.Close()
	close(s.closed)
	return s.left
}

// windDown ends the turn and lets Claude finish its record.
func (p *claudeProcess) windDown(ctx context.Context) error {
	if err := p.session.Interrupt(ctx); err != nil {
		return err
	}
	for {
		p.session.mu.Lock()
		done, background := p.turn == nil && len(p.waiting) == 0, p.background
		p.session.mu.Unlock()
		if done && background > 0 {
			return nil // It would wait for the commands.
		}
		if done {
			return p.finish(ctx)
		}
		select {
		case <-p.changed:
		case <-p.Exited():
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// finish lets a process without work end by itself.
func (p *claudeProcess) finish(ctx context.Context) error {
	_ = p.CloseInput()
	select {
	case <-p.Exited():
	case <-ctx.Done():
	}
	return nil
}

// retire closes a process that has nothing to do. The caller holds the door.
func (p *claudeProcess) retire() error {
	p.session.mu.Lock()
	p.retired = true
	p.session.mu.Unlock()
	err := p.Stop(p.finish)
	<-p.read
	return err
}

// idle reports whether a process has nothing to do.
func (p *claudeProcess) idle() bool {
	return p.turn == nil && len(p.waiting) == 0 && p.background == 0
}

// settle starts the time after which an idle process is closed, or stops it.
func (p *claudeProcess) settle() {
	if !p.idle() || p.ended || p.retired {
		if p.timer != nil {
			p.timer.Stop()
		}
		return
	}
	if p.timer == nil {
		p.timer = time.AfterFunc(p.session.times.rest, p.expire)
	} else {
		p.timer.Reset(p.session.times.rest)
	}
}

func (p *claudeProcess) expire() {
	s := p.session
	if s.enter(s.life) != nil {
		return
	}
	defer s.leave()
	s.mu.Lock()
	current := s.process == p && !p.ended && p.idle() && !s.closing
	rested := time.Since(p.heard) >= s.times.rest
	if current && !rested {
		p.settle()
	}
	s.mu.Unlock()
	if current && rested {
		_ = p.retire()
	}
}

type claudeAnswer struct {
	data json.RawMessage
	err  error
}

func claudeRequest(id, request string) []byte {
	return []byte(`{"type":"control_request","request_id":"` + id + `","request":` + request + `}`)
}

// ask makes a request of the process and waits for the answer.
func (p *claudeProcess) ask(ctx context.Context, request string, into any) error {
	id, answered := uuid.NewString(), make(chan claudeAnswer, 1)
	p.session.mu.Lock()
	p.answers[id] = answered
	p.session.mu.Unlock()
	// A process that has ended says why when it is read.
	unsent := p.WriteLine(ctx, claudeRequest(id, request))
	if unsent != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	select {
	case answer := <-answered:
		if answer.err != nil {
			return answer.err
		}
		if err := json.Unmarshal(answer.data, into); err != nil {
			return fail(ProtocolError, "", fmt.Errorf("read an answer of Claude Code: %w", err))
		}
		return nil
	case <-p.read:
		return errors.Join(errors.New("Claude Code ended"), unsent)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// claudeQueue keeps what the process wrote until somebody has time for it.
type claudeQueue struct {
	mu    sync.Mutex
	lines [][]byte
	added chan struct{}
	ended bool
}

func (q *claudeQueue) add(line []byte, ended bool) {
	q.mu.Lock()
	if q.ended = ended; !ended {
		q.lines = append(q.lines, line)
	}
	q.mu.Unlock()
	select {
	case q.added <- struct{}{}:
	default:
	}
}

func (q *claudeQueue) take() ([][]byte, bool) {
	for {
		q.mu.Lock()
		lines, ended := q.lines, q.ended
		q.lines = nil
		q.mu.Unlock()
		if len(lines) > 0 || ended {
			return lines, len(lines) > 0
		}
		<-q.added
	}
}

// listen reads what the process writes until it ends. It waits for nothing else, so
// Claude never waits either.
func (p *claudeProcess) listen() *claudeQueue {
	queue := &claudeQueue{added: make(chan struct{}, 1)}
	go func() {
		for {
			line, err := p.ReadLine()
			// The last line can be cut short. It can also be whole, but for its end.
			if len(line) > 0 && (err == nil || errors.Is(err, io.ErrUnexpectedEOF) && json.Valid(line)) {
				queue.add(line, false)
			}
			if err != nil {
				queue.add(nil, true)
				return
			}
		}
	}()
	return queue
}

// follow deals with all that the process writes, and with its end.
func (p *claudeProcess) follow(queue *claudeQueue) {
	for lines, more := queue.take(); more; lines, more = queue.take() {
		for _, line := range lines {
			p.hear(line)
		}
	}
	select {
	case <-p.Exited():
	case <-time.After(drainGrace):
	}
	// Commands that it started must not go on beside the next process.
	left := p.Stop(nil)
	p.leaveSession(left)
	p.lease.done()
	close(p.read)
}

// leaveSession tells what became of the work of a process that has ended.
func (p *claudeProcess) leaveSession(left error) {
	s := p.session
	s.mu.Lock()
	defer s.mu.Unlock()
	exit := s.secrets.hideInExit(p.Exit())
	p.ended = true
	if p.timer != nil {
		p.timer.Stop()
	}
	if s.process != p {
		return // It never started.
	}
	s.process = nil
	if p.idle() {
		return // The next message starts another one.
	}
	code := Crashed
	if p.unreadable != "" && exit.Signal == "" && p.endedFor == "" {
		code = ProtocolError
	}
	text := exit.Error()
	if p.endedFor != "" {
		text = "Kami ended it because " + p.endedFor + "; " + text
	}
	if p.unreadable != "" {
		text += "\nIt wrote a line that Kami could not read: " + p.unreadable
	}
	failure := newFailure(code, text)

	if len(p.waiting) > 0 {
		err := p.record.refresh()
		for _, waiting := range slices.Clone(p.waiting) {
			switch {
			case err != nil:
				// Its fate stays open, and whoever recovers the session asks again.
			case p.record.holds(waiting.id):
				p.prove(waiting)
			default:
				p.refuse(waiting)
			}
		}
	}
	if p.background > 0 {
		p.background = 0
		s.tell(Event{Kind: Background})
	}
	if turn := p.turn; turn != nil {
		p.turn = nil
		event := Event{Kind: TurnEnded, TurnID: turn.id, Outcome: Failed, Failure: failure}
		if turn.interrupted || s.closing {
			event.Outcome, event.Failure = Cancelled, nil
		}
		s.tell(event)
	}
	// One that Kami closed in a quiet moment, just as it began a turn by itself, does not
	// end the session.
	if !s.closing && !p.retired {
		s.lost = &failed{failure, errors.Join(exit, left)}
		s.tell(Event{Kind: Exited, Failure: failure})
		s.events.Close()
	}
}
