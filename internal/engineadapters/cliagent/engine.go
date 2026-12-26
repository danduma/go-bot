// Package cliagent runs coding CLI sessions through the engine bridge. The
// journal owns accepted work; the CLI supplies evidence of delivery and results.
package cliagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/harness/clock"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/durablefs"
)

type Backend interface {
	Pick(context.Context, cliagents.Request) (cliagents.Picked, error)
	Open(context.Context, cliagents.OpenSession) (*cliagents.Connection, error)
	Observe(string, driver.Event)
	RanOut(string, string, time.Time)
	// Forget deletes a conversation from the folder of an account. One that is not there
	// is no error.
	Forget(ctx context.Context, account, sessionID string) error
	Activity() (bool, time.Time)
}

type Notice struct {
	Parent string `json:"parent,omitempty"`
	// Source is the SourceRef of the message that the outcome answers.
	Source   string                    `json:"source,omitempty"`
	ID       string                    `json:"id"`
	Session  enginebridge.SessionRef   `json:"session"`
	Run      enginebridge.RunRef       `json:"run"`
	Question *enginebridge.Interaction `json:"question,omitempty"`
	Output   *enginebridge.FinalOutput `json:"output,omitempty"`
	Failure  *enginebridge.Error       `json:"failure,omitempty"`
}

const askedIn = "chat:"

// AskedIn is the SourceRef of a message for which another chat than Parent asked.
func AskedIn(chat string) string { return askedIn + chat }

// AskedIn is that chat, or empty if there is none.
func (n Notice) AskedIn() string {
	if chat, other := strings.CutPrefix(n.Source, askedIn); other {
		return chat
	}
	return ""
}

type Options struct {
	// Root is cliagents.Folders.Session(""). The engine never stores a journal in
	// the workspace, which can be shared with other tasks.
	Root    string
	Backend Backend
	// Notify must deduplicate Notice.ID and return only after accepting it.
	Notify func(context.Context, Notice) error
	// Resource opens a resource already authorized by the caller.
	Resource func(context.Context, enginebridge.ResourceRef) (enginebridge.ResourceReader, error)
	// Tools registers the persisted identity with the Host before opening a worker.
	Tools func(enginebridge.SessionRef, string) driver.ToolServer
	// Began hears that a session which did nothing is at work now. It must not call the
	// engine. May be nil.
	Began func(enginebridge.SessionRef)
	// Relayed hears whether an agent got the message of another: delivered or
	// delivery_failed. It must not call the engine. May be nil.
	Relayed                 func(Peer, string)
	TurnLimit, ProcessLimit int
}

type Engine struct {
	Options
	mu        sync.Mutex
	sessions  map[string]*session
	closed    bool
	pause     bool // tests can stage a durable queue before starting dispatch
	serial    atomic.Uint64
	queue     []*ticket
	active    int
	poolMu    sync.Mutex
	pool      map[string]*process
	life      context.Context
	end       context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
	closeErr  error
}
type ticket struct {
	session   *session
	order     uint64
	grant     chan struct{}
	cancelled bool
}
type process struct {
	owner      *session
	conn       *cliagents.Connection
	idle       bool
	background int
	at         time.Time
}

var _ enginebridge.Engine = (*Engine)(nil)
var _ enginebridge.ConfiguredEngine = (*Engine)(nil)
var _ enginebridge.ScopeDeleter = (*Engine)(nil)

// Open loads all journals before dispatch, preserving queue order across sessions.
func Open(ctx context.Context, o Options) (*Engine, error) {
	if o.Backend == nil {
		return nil, errors.New("CLI backend is required")
	}
	if o.TurnLimit <= 0 || o.TurnLimit > 6 {
		o.TurnLimit = 6
	}
	if o.ProcessLimit <= 0 || o.ProcessLimit > 10 {
		o.ProcessLimit = 10
	}
	o.TurnLimit = min(o.TurnLimit, o.ProcessLimit)
	if err := durablefs.EnsureDirectory(o.Root); err != nil {
		return nil, err
	}
	e := &Engine{Options: o, sessions: map[string]*session{}, pool: map[string]*process{}}
	e.life, e.end = context.WithCancel(context.Background())
	entries, err := os.ReadDir(o.Root)
	if err != nil {
		e.end()
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := uuid.Parse(entry.Name()); err != nil {
			continue
		}
		s, err := e.load(entry.Name())
		if errors.Is(err, errNeverCreated) {
			continue
		}
		if err != nil {
			e.end()
			return nil, err
		}
		e.sessions[s.ref.Handle] = s
		for _, r := range s.data.Runs {
			if r.Order > e.serial.Load() {
				e.serial.Store(r.Order)
			}
		}
	}
	all := e.list()
	sort.Slice(all, func(i, j int) bool { return all[i].firstOrder() < all[j].firstOrder() })
	// Queue every restored session before any worker can take a turn.
	for _, s := range all {
		s.schedule()
	}
	for _, s := range all {
		e.start(s)
		s.nudge()
	}
	return e, nil
}
func (e *Engine) Describe() enginebridge.EngineDescriptor {
	return enginebridge.EngineDescriptor{ID: "cli", Kind: "cli", Name: "CLI agents", Version: enginebridge.Version, Features: enginebridge.Features{Resume: true, Inspect: true, Live: true, Interactions: false, Context: true, Resources: true, BoundaryDelivery: true}}
}
func (e *Engine) Create(ctx context.Context, o enginebridge.SessionOptions) (enginebridge.Session, error) {
	return e.CreateAs(ctx, uuid.NewString(), o)
}

// CreateAs uses a UUID that the caller has saved already, so that it can find the session
// again after a crash.
func (e *Engine) CreateAs(ctx context.Context, id string, o enginebridge.SessionOptions) (enginebridge.Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(id); err != nil {
		return nil, enginebridge.NewError("invalid_input", "a CLI session needs a UUID")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, enginebridge.NewError(driver.Unavailable, "CLI engine is shutting down")
	}
	if e.sessions[id] != nil {
		return nil, enginebridge.NewError("invalid_input", "this CLI session exists already")
	}
	s := e.newSession(id)
	s.data.Options = o
	s.data.Token = uuid.NewString()
	s.data.Context = o.Context.Text
	c := o.Agent
	s.data.Choice = cliagents.Request{CLI: cliagents.CLI(c.CLI), Account: c.Account, Model: c.Model, Channel: o.Channel != ""}
	s.data.Effort = c.Effort
	s.data.Channel = o.Channel
	s.data.AlsoWrite = o.AlsoWrite
	s.data.ReadOnly = o.ReadOnly
	s.data.OneOff = o.OneOff

	if err := durablefs.EnsureDirectory(s.folder()); err != nil {
		return nil, err
	}
	if err := s.save("created", true); err != nil {
		return nil, err
	}
	e.sessions[id] = s
	e.start(s)
	return s, nil
}
func (e *Engine) Resume(ctx context.Context, ref enginebridge.SessionRef) (enginebridge.Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[ref.Handle]
	if ref.EngineRef != "cli" || ref.Version != enginebridge.Version || s == nil {
		return nil, enginebridge.NewError(driver.SessionMissing, "CLI session is unavailable")
	}
	return s, nil
}
func (e *Engine) ResumeConfigured(ctx context.Context, ref enginebridge.SessionRef, c enginebridge.SessionContext) (enginebridge.Session, error) {
	s, err := e.Resume(ctx, ref)
	if err != nil {
		return nil, err
	}
	return s, s.UpdateContext(ctx, c)
}
func (e *Engine) list() []*session {
	e.mu.Lock()
	defer e.mu.Unlock()
	all := make([]*session, 0, len(e.sessions))
	for _, s := range e.sessions {
		all = append(all, s)
	}
	return all
}
func (e *Engine) start(s *session) {
	e.wg.Add(2)
	go func() { defer e.wg.Done(); s.noticeLoop() }()
	go func() { defer e.wg.Done(); s.loop() }()
}
func (e *Engine) enqueue(s *session, order uint64) *ticket {
	t := &ticket{session: s, order: order, grant: make(chan struct{})}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.queue = append(e.queue, t)
	sort.SliceStable(e.queue, func(i, j int) bool { return e.queue[i].order < e.queue[j].order })
	e.dispatch()
	return t
}
func (e *Engine) dispatch() {
	for !e.closed && !e.pause && e.active < e.TurnLimit && len(e.queue) > 0 {
		t := e.queue[0]
		e.queue = e.queue[1:]
		if t.cancelled {
			continue
		}
		e.active++
		e.poolMu.Lock()
		if p := e.pool[t.session.ref.Handle]; p != nil {
			p.idle = false
		}
		e.poolMu.Unlock()
		close(t.grant)
	}
}
func (e *Engine) release(t *ticket) {
	if t == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if t.cancelled {
		return
	}
	t.cancelled = true
	select {
	case <-t.grant:
		e.active--
	default:
	}
	e.dispatch()
}
func (e *Engine) stopping() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.closed }

// ExtraActivity includes queued work and waiting background commands, but a
// finished task's development server and an unanswered question are idle.
func (e *Engine) ExtraActivity() (bool, time.Time) {
	active, since := e.Backend.Activity()
	for _, s := range e.list() {
		s.mu.Lock()
		for _, r := range s.data.Runs {
			if !r.State.Terminal() && (r.State.Execution != "waiting" || s.data.Background > 0) {
				active = true
				if since.IsZero() || r.At.Before(since) {
					since = r.At
				}
			}
		}
		s.mu.Unlock()
	}
	return active, since
}
func (e *Engine) Close(ctx context.Context) error {
	e.closeOnce.Do(func() {
		e.mu.Lock()
		e.closed = true
		e.mu.Unlock()
		e.end()
		for _, s := range e.list() {
			s.nudge()
		}
		e.wg.Wait()
		for _, s := range e.list() {
			s.mu.Lock()
			e.closeErr = errors.Join(e.closeErr, s.diskErr)
			s.mu.Unlock()
		}
	})
	return e.closeErr
}
func (e *Engine) DeleteScope(ctx context.Context, scope string) error {
	if scope == "" || scope == "personal" {
		return enginebridge.NewError("invalid_input", "an application-owned scope is required")
	}
	for _, s := range e.list() {
		s.mu.Lock()
		if s.data.Options.Scope != scope {
			s.mu.Unlock()
			continue
		}
		s.deleted = true
		s.end()
		s.mu.Unlock()
		s.nudge()
		select {
		case <-s.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-s.noticeDone:
		case <-ctx.Done():
			return ctx.Err()
		}
		e.mu.Lock()
		delete(e.sessions, s.ref.Handle)
		e.mu.Unlock()
		if err := os.RemoveAll(s.folder()); err != nil {
			return err
		}
		if err := durablefs.SyncDirectory(e.Root); err != nil {
			return err
		}
	}
	return nil
}

// reserve makes room for a process, and waits until an idle one has gone if there is none.
func (e *Engine) reserve(ctx context.Context, s *session) error {
	id := s.ref.Handle
	e.poolMu.Lock()
	if _, ok := e.pool[id]; ok {
		e.poolMu.Unlock()
		return nil
	}
	var victim string
	var oldest time.Time
	if len(e.pool) >= e.ProcessLimit {
		// First close an idle conversation; only then an old background command.
		for _, background := range []bool{false, true} {
			for key, p := range e.pool {
				if !p.idle || (p.background > 0) != background || p.conn == nil {
					continue
				}
				if victim == "" || p.at.Before(oldest) {
					victim, oldest = key, p.at
				}
			}
			if victim != "" {
				break
			}
		}
		if victim == "" {
			e.poolMu.Unlock()
			return enginebridge.NewError(driver.Unavailable, "all CLI process slots are busy")
		}
	}
	var old *session
	if victim != "" {
		old = e.pool[victim].owner
		old.retiring.Store(true)
		delete(e.pool, victim)
	}
	e.pool[id] = &process{owner: s, at: clock.Now()}
	e.poolMu.Unlock()
	if old != nil {
		request := eviction{done: make(chan struct{})}
		// This has room: a session that left the pool comes back only after it dealt with
		// the request. It must arrive, because the other session rests until then.
		old.evictions <- request
		select {
		case <-request.done:
		case <-old.done:
		case <-ctx.Done():
			e.unreserve(id)
			return ctx.Err()
		}
	}
	return nil
}
func (e *Engine) poolState(id string, c *cliagents.Connection, idle bool, background int) {
	e.poolMu.Lock()
	defer e.poolMu.Unlock()
	if p := e.pool[id]; p != nil {
		p.conn = c
		p.idle = idle
		p.background = background
		p.at = clock.Now()
	}
}
func (e *Engine) unreserve(id string)     { e.poolMu.Lock(); delete(e.pool, id); e.poolMu.Unlock() }
func (e *Engine) folder(id string) string { return filepath.Join(e.Root, id) }
