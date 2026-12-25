package cliagent

import (
	"context"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
)

// slowBackend holds one step of starting a CLI until the step is given up, as a CLI
// that does not answer its handshake does.
type slowBackend struct {
	*fixtureBackend
	hold    string        // "pick", "open", or "process" for a process that a later message starts
	entered chan struct{} // receives when the step has begun
	given   chan struct{} // closed when it was given up
}

func (b *slowBackend) wait(ctx context.Context) error {
	b.entered <- struct{}{}
	<-ctx.Done()
	close(b.given)
	return ctx.Err()
}
func (b *slowBackend) Pick(ctx context.Context, r cliagents.Request) (cliagents.Picked, error) {
	if b.hold == "pick" {
		b.hold = ""
		return cliagents.Picked{}, b.wait(ctx)
	}
	return b.fixtureBackend.Pick(ctx, r)
}
func (b *slowBackend) Open(ctx context.Context, o cliagents.OpenSession) (*cliagents.Connection, error) {
	if b.hold == "open" {
		b.hold = ""
		return nil, b.wait(ctx)
	}
	conn, err := b.fixtureBackend.Open(ctx, o)
	if err == nil && b.hold == "process" {
		b.hold = ""
		conn.Conn = &restingConn{Conn: conn.Conn, backend: b}
	}
	return conn, err
}

// restingConn is a session whose process was closed for having nothing to do. The first
// message has to start another one.
type restingConn struct {
	driver.Conn
	backend *slowBackend
	started bool
}

func (c *restingConn) Send(ctx context.Context, m driver.Message) error {
	if !c.started {
		c.started = true
		return c.backend.wait(ctx)
	}
	return c.Conn.Send(ctx, m)
}
func slowEngine(t *testing.T, root, hold string, paths ...string) (*Engine, *slowBackend) {
	t.Helper()
	b := &slowBackend{fixtureBackend: &fixtureBackend{t: t, recordings: paths}, hold: hold, entered: make(chan struct{}, 1), given: make(chan struct{})}
	e, err := Open(t.Context(), Options{Root: root, Backend: b})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	return e, b
}

// within fails instead of hanging, because the bug is a call that never returns.
func within(t *testing.T, what string, step func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- step() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("%s waited for the CLI to start", what)
	}
}

func TestStopDoesNotWaitForStartingCLI(t *testing.T) {
	for _, hold := range []string{"pick", "open", "process"} {
		t.Run(hold, func(t *testing.T) {
			e, b := slowEngine(t, t.TempDir(), hold, fixture(t, startTurn(renderText(input("next")), endTurn)))
			s := newSession(t, e)
			ref, err := s.Submit(t.Context(), input("work"))
			if err != nil {
				t.Fatal(err)
			}
			<-b.entered
			within(t, "inspect", func() error { _, err := s.Inspect(t.Context(), ref); return err })
			within(t, "stop", func() error { return s.Cancel(t.Context(), ref) })
			if st := await(t, s, ref); st.Execution != "cancelled" || st.Failure != nil {
				t.Fatalf("stopped run: %+v", st)
			}
			select {
			case <-b.given:
			case <-time.After(2 * time.Second):
				t.Fatal("the CLI went on starting for a stopped run")
			}
			next, err := s.Submit(t.Context(), input("next"))
			if err != nil {
				t.Fatal(err)
			}
			if st := await(t, s, next); st.Execution != "completed" {
				t.Fatalf("message after a stop: %+v", st)
			}
			raw := s.(*session)
			raw.mu.Lock()
			defer raw.mu.Unlock()
			if len(raw.data.Runs) != 2 || len(raw.data.Notices) != 2 {
				t.Fatalf("%d runs with %d notices", len(raw.data.Runs), len(raw.data.Notices))
			}
		})
	}
}

func TestSteerAndDeleteDoNotWaitForStartingCLI(t *testing.T) {
	e, b := slowEngine(t, t.TempDir(), "open")
	s := newSession(t, e)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	<-b.entered
	var kept enginebridge.DeliveryRef
	within(t, "steer", func() (err error) {
		kept, err = s.(enginebridge.BoundarySession).Deliver(t.Context(), input("correction"))
		return err
	})
	// The other message still needs the CLI, so stopping one of them does not end the start.
	within(t, "stop", func() error { return s.Cancel(t.Context(), ref) })
	select {
	case <-b.given:
		t.Fatal("stopping one message gave up the start that another needs")
	case <-time.After(50 * time.Millisecond):
	}
	if st, err := s.(enginebridge.BoundarySession).InspectDelivery(t.Context(), kept); err != nil || st.Execution != "queued" {
		t.Fatal(st, err)
	}
	within(t, "delete", func() error { return e.DeleteScope(t.Context(), "application:one") })
}

func TestInstructionsChangedWhileStartingReachTheCLI(t *testing.T) {
	text := renderText(input("work"))
	e, b := slowEngine(t, t.TempDir(), "", fixture(t, startTurn("Updated instructions from Kami:\nNew\n\n"+text, endTurn)))
	release := make(chan struct{})
	e.Backend = &gatedBackend{slowBackend: b, release: release}
	s := newSession(t, e)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	<-b.entered
	within(t, "instructions", func() error {
		return s.UpdateContext(t.Context(), enginebridge.SessionContext{Text: "New"})
	})
	close(release)
	if st := await(t, s, ref); st.Execution != "completed" {
		t.Fatalf("%+v", st)
	}
}

// gatedBackend starts the CLI after a signal.
type gatedBackend struct {
	*slowBackend
	release chan struct{}
}

func (b *gatedBackend) Open(ctx context.Context, o cliagents.OpenSession) (*cliagents.Connection, error) {
	b.entered <- struct{}{}
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return b.slowBackend.Open(ctx, o)
}

func TestStopDuringRecoveryDoesNotContinueTheTurn(t *testing.T) {
	root := t.TempDir()
	e, _ := testEngine(t, root)
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	r.Sent, r.Turn = true, "turn-one"
	r.State.Context, r.State.Execution = "applied", "running"
	s.data.SessionID = "fixture"
	err = s.save("sent", true)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	e, b := slowEngine(t, root, "open")
	<-b.entered
	again, err := e.Resume(t.Context(), ref.Session)
	if err != nil {
		t.Fatal(err)
	}
	within(t, "stop", func() error { return again.Cancel(t.Context(), ref) })
	if st := await(t, again, ref); st.Execution != "cancelled" {
		t.Fatalf("%+v", st)
	}
}

// A message can be withdrawn after it was sent and before a turn began. No end of a turn
// follows, so the refusal has to free the session.
func TestStopBeforeTheTurnBeginsFreesTheSession(t *testing.T) {
	for _, began := range []bool{false, true} {
		e, _ := testEngine(t, t.TempDir())
		e.pause = true
		s := newSession(t, e).(*session)
		ref, err := s.Submit(t.Context(), input("work"))
		if err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		r, _ := s.find(ref)
		r.Sent, r.Cancelled, s.turnLive = true, true, true
		s.finish(r, "cancelled", nil)
		if began {
			s.event(driver.Event{Kind: driver.TurnStarted, TurnID: "late"})
			s.event(driver.Event{Kind: driver.TurnEnded, TurnID: "late", Outcome: driver.Cancelled})
			if s.pendingEnd != nil {
				ev := *s.pendingEnd
				s.pendingEnd = nil
				s.endTurn(ev)
			}
		} else {
			s.event(driver.Event{Kind: driver.Refused, MessageID: r.Message.ID, Outcome: driver.Cancelled})
		}
		live, runs, notices := s.turnLive, len(s.data.Runs), len(s.data.Notices)
		s.mu.Unlock()
		if live || runs != 1 || notices != 1 {
			t.Errorf("began=%v: live=%v, %d runs, %d notices", began, live, runs, notices)
		}
	}
}

// The turn of a stopped message can begin after the next message was sent. Its end is not
// the end of that message, which completes with its own turn.
func TestAMessageAfterAStopGetsItsOwnTurn(t *testing.T) {
	for _, began := range []bool{true, false} {
		e, _ := testEngine(t, t.TempDir())
		e.pause = true
		s := newSession(t, e).(*session)
		first, err := s.Submit(t.Context(), input("work"))
		if err != nil {
			t.Fatal(err)
		}
		second, err := s.Submit(t.Context(), input("go on"))
		if err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		a, _ := s.find(first)
		b, _ := s.find(second)
		a.Sent, a.Cancelled, b.Sent, s.turnLive = true, true, true, true
		s.finish(a, "cancelled", nil)
		turn := func(id string, r *run, outcome driver.Outcome) {
			s.event(driver.Event{Kind: driver.TurnStarted, TurnID: id})
			s.event(driver.Event{Kind: driver.Applied, TurnID: id, MessageID: r.Message.ID})
			s.event(driver.Event{Kind: driver.TurnEnded, TurnID: id, Outcome: outcome})
			if s.pendingEnd != nil {
				ev := *s.pendingEnd
				s.pendingEnd = nil
				s.endTurn(ev)
			}
		}
		if began {
			turn("stopped", a, driver.Cancelled)
		} else {
			s.event(driver.Event{Kind: driver.Refused, MessageID: a.Message.ID, Outcome: driver.Cancelled})
		}
		if b.State.Terminal() {
			t.Errorf("began=%v: the stop also ended the next message: %+v", began, b.State)
		}
		turn("next", b, driver.Completed)
		if a.State.Execution != "cancelled" || b.State.Execution != "completed" || len(s.data.Runs) != 2 {
			t.Errorf("began=%v: %+v, %+v, %d runs", began, a.State, b.State, len(s.data.Runs))
		}
		s.mu.Unlock()
	}
}

// Messages that shared a turn are continued by one of them after a handover. If that one
// ends before it was sent, nothing else would ever end the others.
func TestRunsThatFollowAHandoverEndWithIt(t *testing.T) {
	for _, state := range []string{"cancelled", "failed"} {
		e, _ := testEngine(t, t.TempDir())
		e.pause = true
		s := newSession(t, e).(*session)
		first, err := s.Submit(t.Context(), input("work"))
		if err != nil {
			t.Fatal(err)
		}
		second, err := s.Submit(t.Context(), input("correction"))
		if err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		a, _ := s.find(first)
		b, _ := s.find(second)
		a.Sent, b.Sent = true, true
		s.handover(a, "Quota exhausted.")
		if state == "failed" {
			s.finish(a, "failed", &enginebridge.Error{Code: driver.Unavailable, Message: "No CLI"})
		}
		s.mu.Unlock()
		if state == "cancelled" {
			if err := s.Cancel(t.Context(), first); err != nil {
				t.Fatal(err)
			}
		}
		if st, err := s.Inspect(t.Context(), second); err != nil || st.Execution != state {
			t.Errorf("%s: %+v %v", state, st, err)
		}
	}
}

func TestNoticeNamesTheParent(t *testing.T) {
	e, _ := testEngine(t, t.TempDir(), fixture(t, startTurn(renderText(input("work")), endTurn)))
	told := make(chan Notice, 1)
	e.Notify = func(_ context.Context, n Notice) error { told <- n; return nil }
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Workspace: t.TempDir(), Parent: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Submit(t.Context(), input("work")); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-told:
		if n.Parent != "chat" || n.Output == nil || !strings.HasSuffix(n.ID, ":result") {
			t.Fatalf("%+v", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the parent was not told")
	}
}

// slowHistory is a resumed session whose CLI does not say what it recorded.
type slowHistory struct{ *slowBackend }
type silentConn struct {
	driver.Conn
	backend *slowHistory
}

func (c silentConn) History(ctx context.Context) ([]driver.Turn, error) {
	return nil, c.backend.wait(ctx)
}
func (b *slowHistory) Open(ctx context.Context, o cliagents.OpenSession) (*cliagents.Connection, error) {
	conn, err := b.fixtureBackend.Open(ctx, o)
	if err == nil {
		conn.Conn = silentConn{conn.Conn, b}
	}
	return conn, err
}

func TestStopWhileRecoveryReadsHistory(t *testing.T) {
	root := t.TempDir()
	e, _ := testEngine(t, root)
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	r.Sent, r.Turn = true, "turn-one"
	r.State.Context, r.State.Execution = "applied", "running"
	s.data.SessionID = "fixture"
	message := r.Message.ID
	err = s.save("sent", true)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	b := &slowHistory{slowBackend: &slowBackend{fixtureBackend: &fixtureBackend{t: t, recordings: []string{historyFixture(t, message, "inProgress", "", "")}}, entered: make(chan struct{}, 1), given: make(chan struct{})}}
	e, err = Open(t.Context(), Options{Root: root, Backend: b})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	<-b.entered
	again, err := e.Resume(t.Context(), ref.Session)
	if err != nil {
		t.Fatal(err)
	}
	within(t, "stop", func() error { return again.Cancel(t.Context(), ref) })
	if st := await(t, again, ref); st.Execution != "cancelled" || st.Failure != nil {
		t.Fatalf("%+v", st)
	}
}

// movingBackend takes long to find the next account.
type movingBackend struct{ *slowBackend }

func (b movingBackend) Pick(ctx context.Context, r cliagents.Request) (cliagents.Picked, error) {
	if len(r.Tried) > 0 {
		return cliagents.Picked{}, b.wait(ctx)
	}
	return b.fixtureBackend.Pick(ctx, r)
}

func TestStopWhileMovingToAnotherAccount(t *testing.T) {
	tail := `{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-one","status":"failed","error":{"message":"Quota exhausted","codexErrorInfo":"usageLimitExceeded"}}}}}
`
	b := movingBackend{&slowBackend{fixtureBackend: &fixtureBackend{t: t, recordings: []string{fixture(t, startTurn(renderText(input("work")), tail))}}, entered: make(chan struct{}, 1), given: make(chan struct{})}}
	e, err := Open(t.Context(), Options{Root: t.TempDir(), Backend: b})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	s := newSession(t, e)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	<-b.entered
	within(t, "stop", func() error { return s.Cancel(t.Context(), ref) })
	if st := await(t, s, ref); st.Execution != "cancelled" || st.Failure != nil {
		t.Fatalf("%+v", st)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.opened != 1 {
		t.Fatalf("a stopped task was moved: %d opens", b.opened)
	}
}
