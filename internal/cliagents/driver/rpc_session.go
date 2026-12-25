package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

// Codex and agy both talk JSON-RPC in lines. This file is what their sessions have in
// common: one process at a time, none while there is nothing to do, and messages whose
// fate is told exactly once. What the lines mean is up to an rpcDialect.

const rpcStart = time.Minute // for the opening handshake

// rpcSession is a conversation.
type rpcSession struct {
	name    string // of the CLI, for people
	dialect func(*rpcProcess) rpcDialect
	options Options
	rest    time.Duration // before a process with nothing to do is closed
	events  *Events
	life    context.Context // ends with Close
	end     context.CancelFunc
	// door is held by whoever starts or ends a process or adds a message, so that no
	// message goes to a process that is about to be closed.
	door   chan struct{}
	closed chan struct{}
	left   error // from Close

	mu      sync.Mutex
	id      string
	opened  bool
	begun   bool            // the CLI has the conversation, so it must not begin another one
	known   map[string]bool // messages that are in it
	secrets secrets
	process *rpcProcess
	closing bool
	lost    *failed // the end of a process in the middle of its work, and of this session
}

// rpcDialect is one CLI's way of talking. All but command, open and history are called with the
// session's mutex held, and must not wait.
type rpcDialect interface {
	// command returns the arguments, and adds to the environment what the process needs.
	command(env *Environment) []string
	// open goes through the handshake and returns the id of the conversation. It
	// resumes the one named, or begins one if the name is empty.
	open(ctx context.Context, resume string) (string, error)
	history(ctx context.Context) ([]Turn, error)
	// pump sends what can be sent now. It is called after every change.
	pump()
	// interrupt ends the running turn. The messages it ends are marked already.
	interrupt()
	notified(method string, params json.RawMessage)
	// asked answers a request of the CLI. With false it is told that there is no answer.
	asked(method string, params json.RawMessage) (any, bool)
}

// rpcProcess is one process of a session. The session's mutex guards its fields.
type rpcProcess struct {
	*Process
	session *rpcSession
	dialect rpcDialect
	lease   Lease
	read    chan struct{} // closed when all it wrote has been dealt with
	changed chan struct{} // holds something after each line
	timer   *time.Timer

	calls   int
	replies map[int]func(json.RawMessage, *rpcError)
	unsent  [][]byte
	wake    chan struct{}

	turn       *rpcTurn
	waiting    []*rpcMessage
	background map[string]rpcTool // commands that outlived their turn
	heard      time.Time
	noted      map[string]bool // notices that were given
	retired    bool            // closed because it had nothing to do
	ended      bool
	unreadable string // a whole line that made no sense
}

type rpcTurn struct {
	id          string
	interrupted bool // Kami asked for its end
	tools       map[string]rpcTool
	usage       *Usage
	context     int64 // tokens in the last request and its answer
}

type rpcTool struct {
	turn, label, text, process string
	more                       json.RawMessage // of the call, that text does not say
}

// rpcMessage is a message that is not proven to be in the conversation.
type rpcMessage struct {
	Message
	sent        bool
	late        bool   // it could not join a turn, so it waits for the next one
	turn        string // that the CLI said it goes to
	interrupted bool   // Kami asked for the end of all that was given up to here
}

type rpcError struct {
	Code    int
	Message string
}

func (e *rpcError) Error() string { return fmt.Sprintf("%s (%d)", e.Message, e.Code) }

func openRPC(ctx context.Context, name string, o Options, rest time.Duration, dialect func(*rpcProcess) rpcDialect) (*rpcSession, error) {
	s := &rpcSession{name: name, dialect: dialect, options: o, rest: rest, events: NewEvents(), door: make(chan struct{}, 1),
		closed: make(chan struct{}), id: o.SessionID, begun: o.SessionID != "", known: map[string]bool{}}
	s.life, s.end = context.WithCancel(context.Background())
	if err := s.start(ctx); err != nil {
		s.end()
		s.events.Drop()
		return nil, err
	}
	return s, nil
}

func (s *rpcSession) enter(ctx context.Context) error {
	select {
	case s.door <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *rpcSession) leave() { <-s.door }

func (s *rpcSession) SessionID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.id
}

func (s *rpcSession) Events() <-chan Event { return s.events.Out() }

// tell reports an event. Callers hold the mutex, so events keep their order.
func (s *rpcSession) tell(event Event) { s.events.Add(s.secrets.hideIn(event)) }

// start starts a process and waits until it can take messages. The caller holds the
// door, or is the only one who knows the session.
func (s *rpcSession) start(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, rpcStart)
	defer cancel()
	defer context.AfterFunc(s.life, cancel)()

	lease, err := s.options.Process(ctx)
	if err != nil {
		return err
	}
	p := &rpcProcess{session: s, lease: lease, read: make(chan struct{}), changed: make(chan struct{}, 1), wake: make(chan struct{}, 1),
		replies: map[int]func(json.RawMessage, *rpcError){}, background: map[string]rpcTool{}, noted: map[string]bool{}, heard: time.Now()}
	env := toolEnvironment(lease.Environment, s.options.Tools)
	p.dialect = s.dialect(p)
	arguments := p.dialect.command(&env)
	if p.Process, err = Start(env, s.options.Workspace, arguments...); err != nil {
		lease.done()
		return err
	}
	s.mu.Lock()
	s.secrets = secretsOf(env)
	resume := ""
	if s.begun {
		resume = s.id
	}
	s.mu.Unlock()
	go p.write()
	go p.follow()
	id, err := p.dialect.open(ctx, resume)
	if err == nil {
		s.mu.Lock()
		if p.ended || s.closing {
			err = errors.New(s.name + " ended")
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

// whyNot explains why a process did not start.
func (p *rpcProcess) whyNot(err error, hidden secrets) error {
	name := p.session.name
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fail(Unavailable, hidden.hide(strings.TrimSpace(name+" did not start in time. "+p.Stderr())), err)
	}
	if errors.As(err, new(failed)) {
		return err
	}
	exit := hidden.hideInExit(p.Exit())
	code := Unavailable
	if exit.Signal == "" && (p.unreadable != "" || strings.Contains(exit.Stderr, "unexpected argument") || strings.Contains(exit.Stderr, "unknown command")) {
		code = ProtocolError
	}
	return fail(code, exit.Error(), exit)
}

// History asks the CLI, and starts one for that if none is running.
func (s *rpcSession) History(ctx context.Context) ([]Turn, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.leave()
	s.mu.Lock()
	p, begun, closing, hidden := s.process, s.begun, s.closing, s.secrets
	s.mu.Unlock()
	if p == nil {
		if closing {
			return nil, errors.New("the session is closed")
		}
		if !begun {
			return nil, nil
		}
		if err := s.start(ctx); err != nil {
			var why failed
			if errors.As(err, &why) && why.failure.Code == SessionMissing {
				return nil, nil // It ended before it had recorded anything.
			}
			return nil, err
		}
		s.mu.Lock()
		p = s.process
		s.mu.Unlock()
		if p == nil {
			return nil, errors.New(s.name + " ended")
		}
	}
	turns, err := p.dialect.history(ctx)
	for at := range turns {
		turns[at].Final = hidden.hide(turns[at].Final)
	}
	return turns, err
}

// Send gives the CLI a message. If a turn is running, it joins that turn, and otherwise
// it starts one. A message that comes just as a turn ends goes to the next one. The CLI
// cannot take a message at every moment, so it can be written a little later; until then
// Interrupt and the end of the process refuse it.
func (s *rpcSession) Send(ctx context.Context, m Message) error {
	if strings.TrimSpace(m.Text) == "" && len(m.Images)+len(m.Files) == 0 {
		return errors.New("a message for " + s.name + " is empty")
	}
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.leave()
	for started := 0; ; {
		s.mu.Lock()
		p := s.process
		var err error
		switch {
		case s.closing:
			err = errors.New("the session is closed")
		case s.lost != nil:
			err = *s.lost
		case s.known[m.ID] || p != nil && p.find(m.ID) != nil:
			err = fmt.Errorf("message %s was sent already", m.ID)
		}
		if err != nil {
			s.mu.Unlock()
			return err
		}
		if p != nil && !p.ended && !(p.idle() && p.lease.outdated()) {
			p.waiting = append(p.waiting, &rpcMessage{Message: m})
			p.dialect.pump()
			p.settle()
			s.mu.Unlock()
			return nil
		}
		s.mu.Unlock()
		switch {
		case p == nil:
			if started++; started > 3 {
				return fail(Crashed, s.name+" ends each time as soon as it has started", nil)
			}
			err = s.start(ctx)
		default:
			err = p.retire()
		}
		if err != nil {
			return err
		}
	}
}

// Steer is the same as Send.
func (s *rpcSession) Steer(ctx context.Context, m Message) error { return s.Send(ctx, m) }

func (s *rpcSession) Interrupt(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.process
	if p == nil || p.ended || p.turn == nil && len(p.waiting) == 0 {
		return nil
	}
	if p.turn != nil {
		p.turn.interrupted = true
	}
	for _, m := range slices.Clone(p.waiting) {
		m.interrupted = true
		if !m.sent {
			p.refuse(m, nil)
		}
	}
	if p.turn != nil || len(p.waiting) > 0 {
		p.dialect.interrupt()
	}
	p.settle()
	return nil
}

func (s *rpcSession) Close() error {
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

// windDown ends the turn and lets the CLI finish its record.
func (p *rpcProcess) windDown(ctx context.Context) error {
	if err := p.session.Interrupt(ctx); err != nil {
		return err
	}
	for {
		p.session.mu.Lock()
		done, background := p.turn == nil && len(p.waiting) == 0, len(p.background)
		p.session.mu.Unlock()
		if done && background > 0 {
			return nil // It could wait for the commands.
		}
		if done {
			return p.finishUp(ctx)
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

// finishUp lets a process without work end by itself.
func (p *rpcProcess) finishUp(ctx context.Context) error {
	_ = p.CloseInput()
	select {
	case <-p.Exited():
	case <-ctx.Done():
	}
	return nil
}

// retire closes a process that has nothing to do. The caller holds the door.
func (p *rpcProcess) retire() error {
	p.session.mu.Lock()
	p.retired = true
	p.session.mu.Unlock()
	err := p.Stop(p.finishUp)
	<-p.read
	return err
}

func (p *rpcProcess) idle() bool {
	return p.turn == nil && len(p.waiting) == 0 && len(p.background) == 0
}

// settle starts the time after which an idle process is closed, or stops it.
func (p *rpcProcess) settle() {
	switch {
	case !p.idle() || p.ended || p.retired:
		if p.timer != nil {
			p.timer.Stop()
		}
	case p.timer == nil:
		p.timer = time.AfterFunc(p.session.rest, p.expire)
	default:
		p.timer.Reset(p.session.rest)
	}
}

func (p *rpcProcess) expire() {
	s := p.session
	if s.enter(s.life) != nil {
		return
	}
	defer s.leave()
	s.mu.Lock()
	current := s.process == p && !p.ended && p.idle() && !s.closing
	rested := time.Since(p.heard) >= s.rest
	if current && !rested {
		p.settle()
	}
	s.mu.Unlock()
	if current && rested {
		_ = p.retire()
	}
}

// say queues a line. Nobody who holds the mutex waits for the CLI to read, because it
// may be waiting for us to read.
func (p *rpcProcess) say(line any) {
	data, err := json.Marshal(line)
	if err != nil {
		panic(err) // Only our own maps of strings come here.
	}
	p.unsent = append(p.unsent, data)
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *rpcProcess) write() {
	for {
		p.session.mu.Lock()
		lines := p.unsent
		p.unsent = nil
		p.session.mu.Unlock()
		for _, line := range lines {
			if p.WriteLine(context.Background(), line) != nil {
				// It ended, or can take no more. What became of its work is told then.
				_ = p.Stop(nil)
				return
			}
		}
		if len(lines) > 0 {
			continue
		}
		select {
		case <-p.wake:
		case <-p.read:
			return
		}
	}
}

type object = map[string]any

// call makes a request. The reply is dealt with while the mutex is held.
func (p *rpcProcess) call(method string, params object, reply func(json.RawMessage, *rpcError)) {
	p.calls++
	p.replies[p.calls] = reply
	p.say(object{"jsonrpc": "2.0", "id": p.calls, "method": method, "params": params})
}

func (p *rpcProcess) notify(method string, params object) {
	line := object{"jsonrpc": "2.0", "method": method}
	if params != nil {
		line["params"] = params
	}
	p.say(line)
}

// ask makes a request and waits for the reply. The caller does not hold the mutex. An
// error of the CLI is an *rpcError.
func (p *rpcProcess) ask(ctx context.Context, method string, params object, into any) error {
	answered := make(chan error, 1)
	p.session.mu.Lock()
	p.call(method, params, func(result json.RawMessage, refusal *rpcError) {
		switch {
		case refusal != nil:
			answered <- refusal
		case into == nil:
			answered <- nil
		default:
			err := json.Unmarshal(result, into)
			if err != nil {
				err = fail(ProtocolError, "", fmt.Errorf("read the answer of %s to %s: %w", p.session.name, method, err))
			}
			answered <- err
		}
	})
	p.session.mu.Unlock()
	select {
	case err := <-answered:
		return err
	case <-p.read:
		select {
		case err := <-answered:
			return err
		default:
			return errors.New(p.session.name + " ended")
		}
	case <-ctx.Done():
		return ctx.Err()
	}
}

// follow deals with all that the process writes, and with its end. Nothing in it waits,
// so the CLI never waits either.
func (p *rpcProcess) follow() {
	for {
		line, err := p.ReadLine()
		// The last line can be cut short. It can also be whole, but for its end.
		if len(line) > 0 && (err == nil || errors.Is(err, io.ErrUnexpectedEOF) && json.Valid(line)) {
			p.hear(line)
		}
		if err != nil {
			break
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

func (p *rpcProcess) hear(data []byte) {
	var line struct {
		ID             json.RawMessage
		Method         string
		Params, Result json.RawMessage
		Error          *rpcError
	}
	err := json.Unmarshal(data, &line)
	s := p.session
	s.mu.Lock()
	defer s.mu.Unlock()
	p.heard = time.Now()
	hasID := len(line.ID) > 0 && string(line.ID) != "null"
	switch {
	case err != nil:
		p.unreadable = s.secrets.shortened(string(data))
	case line.Method != "" && hasID:
		answer := object{"jsonrpc": "2.0", "id": line.ID}
		if result, ok := p.dialect.asked(line.Method, line.Params); ok {
			answer["result"] = result
		} else {
			// Nobody is there to decide anything, and in silence it would wait for ever.
			answer["error"] = object{"code": -32601, "message": "Kami does not answer this request. Go on without it."}
		}
		p.say(answer)
	case line.Method != "":
		p.dialect.notified(line.Method, line.Params)
	case hasID:
		var id int
		if json.Unmarshal(line.ID, &id) != nil {
			break
		}
		if reply := p.replies[id]; reply != nil {
			delete(p.replies, id)
			reply(line.Result, line.Error)
		}
	}
	p.dialect.pump()
	p.settle()
	select {
	case p.changed <- struct{}{}:
	default:
	}
}

// take reads the content of a line, and remembers one that makes no sense.
func (p *rpcProcess) take(data json.RawMessage, into any) bool {
	if err := json.Unmarshal(data, into); err != nil {
		p.unreadable = p.session.secrets.shortened(string(data))
		return false
	}
	return true
}

func (p *rpcProcess) turnID() string {
	if p.turn == nil {
		return ""
	}
	return p.turn.id
}

func (p *rpcProcess) find(id string) *rpcMessage {
	for _, m := range p.waiting {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// begin starts a turn, unless one is running.
func (p *rpcProcess) begin(id string) {
	if p.turn != nil {
		return
	}
	p.turn = &rpcTurn{id: id, tools: map[string]rpcTool{}}
	for _, m := range p.waiting {
		// Kami asked for its end before the CLI had begun.
		p.turn.interrupted = p.turn.interrupted || m.sent && m.interrupted
	}
	p.session.tell(Event{Kind: TurnStarted, TurnID: id})
}

func (p *rpcProcess) drop(m *rpcMessage) {
	p.waiting = slices.DeleteFunc(p.waiting, func(other *rpcMessage) bool { return other == m })
}

// prove reports that a message is in the conversation, in this turn.
func (p *rpcProcess) prove(m *rpcMessage, turn string) {
	p.drop(m)
	p.session.known[m.ID], p.session.begun = true, true
	p.session.tell(Event{Kind: Applied, TurnID: turn, MessageID: m.ID})
}

// refuse reports that a message is not in the conversation and will not be.
func (p *rpcProcess) refuse(m *rpcMessage, failure error) {
	p.drop(m)
	event := Event{Kind: Refused, MessageID: m.ID}
	if m.interrupted {
		event.Outcome = Cancelled
	}
	var why failed
	if errors.As(failure, &why) {
		event.Failure = why.failure
	}
	p.session.tell(event)
}

// reject deals with a message that the CLI would not take. Without a running turn it is
// a turn that failed, so that the reason is seen and the message is not sent for ever.
func (p *rpcProcess) reject(m *rpcMessage, failure error) {
	alone := p.turn == nil
	if alone {
		p.begin(m.ID)
	}
	p.refuse(m, failure)
	if alone {
		p.finish(Failed, failure)
	}
}

func (p *rpcProcess) startTool(id string, tool rpcTool) {
	if p.turn == nil {
		return
	}
	if _, found := p.turn.tools[id]; found {
		return
	}
	tool.turn = p.turn.id
	p.turn.tools[id] = tool
	p.session.tell(p.session.secrets.ofTool(Event{Kind: ToolStarted, TurnID: tool.turn, ToolID: id, Label: tool.label}, tool.text, tool.more))
}

func (p *rpcProcess) endTool(id, text string, outcome Outcome, more ...json.RawMessage) {
	var tool rpcTool
	found := false
	if p.turn != nil {
		tool, found = p.turn.tools[id]
		delete(p.turn.tools, id)
	}
	behind := false
	if !found {
		if tool, behind = p.background[id]; !behind {
			return
		}
		delete(p.background, id)
	}
	p.session.tell(p.session.secrets.ofTool(Event{Kind: ToolEnded, TurnID: tool.turn, ToolID: id, Label: tool.label, Outcome: outcome}, text, more...))
	if behind {
		p.tellBackground()
	}
}

func (p *rpcProcess) tellBackground() {
	var names []string
	for _, tool := range p.background {
		names = append(names, tool.text)
	}
	slices.Sort(names)
	p.session.tell(Event{Kind: Background, TurnID: p.turnID(), Running: len(names), Text: strings.Join(names, "\n")})
}

// finish ends the running turn.
func (p *rpcProcess) finish(outcome Outcome, failure error) {
	turn := p.turn
	var ids []string
	for id := range turn.tools {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		p.endTool(id, "", Cancelled)
	}
	if turn.usage != nil {
		turn.usage.Context = turn.context
		p.session.tell(Event{Kind: UsageChanged, TurnID: turn.id, Usage: turn.usage})
	}
	event := Event{Kind: TurnEnded, TurnID: turn.id, Outcome: outcome}
	var why failed
	if errors.As(failure, &why) {
		event.Failure = why.failure
	}
	p.turn = nil
	p.session.tell(event)
}

// note gives a notice once.
func (p *rpcProcess) note(text string) {
	if !p.noted[text] {
		p.noted[text] = true
		p.session.tell(Event{Kind: Notice, TurnID: p.turnID(), Text: text})
	}
}

// leaveSession tells what became of the work of a process that has ended.
func (p *rpcProcess) leaveSession(left error) {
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
	code, text := Crashed, exit.Error()
	if p.unreadable != "" {
		text += "\nIt wrote a line that Kami could not read: " + p.unreadable
		if exit.Signal == "" {
			code = ProtocolError
		}
	}
	failure := newFailure(code, text)
	for _, m := range slices.Clone(p.waiting) {
		if !m.sent {
			p.refuse(m, nil)
			continue
		}
		// Its fate stays open, and History knows it. So the conversation may exist.
		s.begun = true
	}
	if len(p.background) > 0 {
		clear(p.background)
		p.tellBackground()
	}
	if turn := p.turn; turn != nil {
		if turn.interrupted || s.closing {
			p.finish(Cancelled, nil)
		} else {
			p.finish(Failed, failed{failure, nil})
		}
	}
	if !s.closing && !p.retired {
		s.lost = &failed{failure, errors.Join(exit, left)}
		s.tell(Event{Kind: Exited, Failure: failure})
		s.events.Close()
	}
}

// withFiles names the attached files in the text of a message.
func withFiles(text string, files []string) string {
	if len(files) == 0 {
		return text
	}
	return text + "\n\nAttached files:\n- " + strings.Join(files, "\n- ")
}
