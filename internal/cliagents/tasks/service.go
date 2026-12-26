package tasks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"kami/enginebridge"
	sessionformat "kami/harness/session"
	"kami/internal/agentfs"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/engineadapters/cliagent"
)

// Options are what the service needs from the Host.
type Options struct {
	Folders  cliagents.Folders
	Programs driver.Programs           // starts git within the same bounds as a CLI
	Home     func(owner bool) []string // variables of the lasting homes; may be nil
	// Pick is the resolver that the engine uses too.
	Pick func(context.Context, cliagents.Request) (cliagents.Picked, error)
	// Context returns the notes and rules of the task's place. May be nil.
	Context func(context.Context, Task) (string, error)
	// Withdraw takes back what a stopped task still asks the owner to approve. May be nil.
	Withdraw func(task, why string) error
	Publish  func(name string, data any) // named events; may be nil
	// Limit refuses a folder that a task may not have. Only a simulation has one, because
	// its agents run without the sandbox that is the boundary otherwise.
	Limit agentfs.Limit
}

// Event is the data of agent.task.queued, started, steered, waiting, completed, failed and cancelled,
// and of agent.helper.started, completed, failed and stopped.
type Event struct {
	Task    string              `json:"task"`
	Helper  string              `json:"helper,omitempty"`
	Parent  string              `json:"parent,omitempty"`
	Job     string              `json:"job"`
	Failure *enginebridge.Error `json:"failure,omitempty"`
}

// Service has one entry for each task until that is deleted. Its lock is never held while
// the engine, git or the Host is asked.
type Service struct {
	Options
	path string

	mu     sync.Mutex
	engine *cliagent.Engine // nil until Attach has tidied up
	tasks  map[string]*entry

	attached   chan struct{} // closed when engine is set
	attachOnce sync.Once
}

type entry struct {
	task  Task
	ready chan struct{} // closed when starting it is over, well or not
	// giving is held while the task is given work, or is given to another agent. So no
	// message goes to a session that is about to be removed.
	giving chan struct{}
	moved  chan struct{} // while task.Replaced; closed when that is over
	next   string        // the task that took over
	// stepping is set while a workflow reads what a OneOff task does. It changes only while
	// giving is held. No workflow outlives the Host, so it is not saved.
	stepping bool
	// untold is set until agent.task.queued is out. The agent can begin before that, and
	// began keeps it until then.
	untold, began bool
}

func newEntry(task Task) *entry {
	return &entry{task: task, ready: make(chan struct{}), giving: make(chan struct{}, 1)}
}

func (e *entry) hold(ctx context.Context) error {
	select {
	case e.giving <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *entry) release() { <-e.giving }

// Open reads the saved tasks. Notice works at once, and everything else after Attach.
func Open(o Options) (*Service, error) {
	s := &Service{Options: o, path: filepath.Join(filepath.Dir(o.Folders.State()), "tasks.json"), tasks: map[string]*entry{}, attached: make(chan struct{})}
	saved, err := readTasks(s.path)
	if err != nil {
		return nil, err
	}
	for _, task := range saved {
		e := newEntry(task)
		close(e.ready)
		s.tasks[task.ID] = e
	}
	return s, nil
}

// Attach finishes what an earlier Host was in the middle of. An error is about leftovers
// that will be tried again; the service works all the same.
func (s *Service) Attach(ctx context.Context, engine *cliagent.Engine) error {
	var problems []error
	for _, task := range s.all() {
		if !task.Deleting && !task.Started {
			// The Host stopped inside Start. If the message got through, the task runs and
			// its chat will hear of it. If not, nobody was ever told that there is one.
			view, err := engine.View(ctx, task.ref(), 0)
			if err == nil && len(view.Runs) > 0 {
				problems = append(problems, s.change(task.ID, func(t *Task) { t.Started = true }))
				continue
			}
			task.Deleting = true
		}
		if task.Deleting {
			_, err := s.remove(ctx, engine, task.ID)
			problems = append(problems, err)
		}
	}
	for _, task := range s.all() {
		if task.OneOff && !task.continued() {
			problems = append(problems, s.abandon(ctx, engine, task))
		}
		if !task.Replaced || task.Deleting {
			continue
		}
		// The Host stopped while another agent took over the app. Either that one is there
		// by now, or this one goes on.
		if slices.ContainsFunc(s.all(), func(other Task) bool { return !other.Replaced && !other.Deleting && other.sameApp(task) }) {
			_, err := s.remove(ctx, engine, task.ID)
			problems = append(problems, err)
		} else {
			problems = append(problems, s.change(task.ID, func(t *Task) { t.Replaced = false }))
		}
	}
	problems = append(problems, s.settleHelpers(ctx, engine))
	s.mu.Lock()
	s.engine = engine
	s.mu.Unlock()
	s.attachOnce.Do(func() { close(s.attached) })
	return errors.Join(problems...)
}

func (s *Service) running() (*cliagent.Engine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.engine == nil {
		return nil, enginebridge.NewError(driver.Unavailable, "CLI agents are still starting")
	}
	return s.engine, nil
}

// all returns the tasks, the oldest first, also those that are being deleted.
func (s *Service) all() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.allLocked()
}

func (s *Service) allLocked() []Task {
	all := make([]Task, 0, len(s.tasks))
	for _, e := range s.tasks {
		all = append(all, e.task.clone())
	}
	slices.SortFunc(all, byAge)
	return all
}

// change saves an edit of one task, or leaves the task as it was.
func (s *Service) change(id string, edit func(*Task)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.tasks[id]
	if e == nil {
		return invalid("there is no task %s", id)
	}
	before := e.task
	e.task = before.clone()
	edit(&e.task)
	if err := writeTasks(s.path, s.allLocked()); err != nil {
		e.task = before
		return err
	}
	return nil
}

// Task returns what is saved of a task or helper. It works before Attach. What a duty asks
// for holds for the whole task, so a helper has the approval of its orchestrator.
func (s *Service) Task(id string) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.tasks[id]; e != nil {
		task := e.task.clone()
		if lead := s.tasks[task.Lead]; lead != nil {
			task.Approval = lead.task.clone().Approval
		}
		return task, true
	}
	return Task{}, false
}

// find returns a task that the caller may direct, once it has started. An empty caller is
// the Host itself. While another agent takes over an app, it waits and returns the one
// that has the app then.
func (s *Service) find(ctx context.Context, caller, id string) (Task, error) {
	asked := id
	for {
		s.mu.Lock()
		e := s.tasks[id]
		s.mu.Unlock()
		if e == nil {
			break
		}
		select {
		case <-e.ready:
		case <-ctx.Done():
			return Task{}, ctx.Err()
		}
		s.mu.Lock()
		task, current, moved := e.task.clone(), s.tasks[id] == e, e.moved
		s.mu.Unlock()
		if caller != "" && !task.belongs(caller) {
			break
		}
		if moved != nil {
			select {
			case <-moved:
			case <-ctx.Done():
				return Task{}, ctx.Err()
			}
			s.mu.Lock()
			if e.next != "" {
				id = e.next
			}
			s.mu.Unlock()
			continue
		}
		if !current || task.Deleting {
			break
		}
		return task, nil
	}
	return Task{}, invalid("this chat has no task %q; list_agents shows its tasks", asked)
}

// give is find for a caller that gives the task work. Nobody else does, and no other agent
// takes over, until release is called.
func (s *Service) give(ctx context.Context, caller, id string) (task Task, release func(), err error) {
	for {
		if task, err = s.find(ctx, caller, id); err != nil {
			return Task{}, nil, err
		}
		s.mu.Lock()
		e := s.tasks[task.ID]
		s.mu.Unlock()
		if e == nil {
			continue
		}
		if err := e.hold(ctx); err != nil {
			return Task{}, nil, err
		}
		s.mu.Lock()
		usable := s.tasks[task.ID] == e && !e.task.Replaced && !e.task.Deleting
		task = e.task.clone()
		s.mu.Unlock()
		if usable {
			return task, e.release, nil
		}
		e.release()
	}
}

func (s *Service) publish(name string, task Task, failure *enginebridge.Error) {
	if s.Publish == nil {
		return
	}
	if task.Lead != "" {
		switch name {
		case "queued":
			name = "started"
		case "cancelled":
			name = "stopped"
		}
		s.Publish("agent.helper."+name, Event{Task: task.Lead, Helper: task.ID, Job: task.Job, Failure: failure})
	} else {
		s.Publish("agent.task."+name, Event{Task: task.ID, Parent: task.Parent, Job: task.Job, Failure: failure})
	}
}

// tellQueued tells of a new task, and then that it has begun if it has already.
func (s *Service) tellQueued(task Task) {
	s.publish("queued", task, nil)
	s.mu.Lock()
	e := s.tasks[task.ID]
	began := e != nil && e.began
	if e != nil {
		e.untold, e.began = false, false
	}
	s.mu.Unlock()
	if began {
		s.publish("started", task, nil)
	}
}

// Began is for cliagent.Options.Began. A helper has told of its start already.
func (s *Service) Began(ref enginebridge.SessionRef) {
	s.mu.Lock()
	e := s.tasks[ref.Handle]
	if e == nil || e.task.Deleting || e.task.Lead != "" {
		s.mu.Unlock()
		return
	}
	if e.untold {
		e.began = true
		s.mu.Unlock()
		return
	}
	task := e.task.clone()
	s.mu.Unlock()
	s.publish("started", task, nil)
}

// Notice wraps the delivery to chats, for cliagent.Options.Notify. It works before Attach,
// because the engine delivers old notices as soon as it is open.
func (s *Service) Notice(deliver func(context.Context, Task, cliagent.Notice) error) func(context.Context, cliagent.Notice) error {
	return func(ctx context.Context, n cliagent.Notice) error {
		s.mu.Lock()
		task := Task{ID: n.Session.Handle, Parent: n.Parent}
		if e := s.tasks[task.ID]; e != nil {
			task = e.task.clone()
			e.began = false // This news is newer.
		}
		s.mu.Unlock()
		if task.Deleting {
			return nil
		}
		if task.Lead != "" {
			return s.helperNews(ctx, task, n)
		}
		if n.Question == nil {
			if err := s.closeTeam(ctx, task); err != nil {
				return err
			}
		}
		if task.tells(n.Run) {
			if err := deliver(ctx, task, n); err != nil {
				return err
			}
		}
		switch {
		case n.Question != nil:
			s.publish("waiting", task, nil)
		case n.Failure != nil:
			s.publish("failed", task, n.Failure)
		case n.Output != nil:
			s.publish("completed", task, nil)
		default:
			s.publish("cancelled", task, nil)
		}
		return nil
	}
}

// Message is what a chat tells a task. Caller comes from the Host, never from arguments.
type Message struct {
	Caller, ID, Text string
	Question         string // the id of the question that Text answers
	Approval                // of the turn that sends it
}

// Send joins the running turn, or continues the session of a task that waits or has ended.
// While a workflow still reads a step, the message is part of that step.
func (s *Service) Send(ctx context.Context, m Message) error {
	engine, err := s.running()
	if err != nil {
		return err
	}
	if strings.TrimSpace(m.Text) == "" {
		return invalid("a message is required")
	}
	task, release, err := s.give(ctx, m.Caller, m.ID)
	if err != nil {
		return err
	}
	defer release()
	if err := s.approve(task, m.Approval); err != nil {
		return err
	}
	if task.OneOff && !task.continued() && !s.stepping(task.ID) {
		// The CLI can be in a turn of its own by now, because a command that the step left
		// running has ended. The workflow did not wait for that, and the chat did not ask.
		view, err := engine.View(ctx, task.ref(), 0)
		if err != nil {
			return err
		}
		if err := s.change(task.ID, func(t *Task) {
			for _, run := range view.Runs {
				t.StepRuns = append(t.StepRuns, run.Ref.Handle)
			}
		}); err != nil {
			return err
		}
	}
	if m.Question == "" {
		return s.deliver(ctx, engine, task, m.Caller, m.Text)
	}
	session, err := engine.ToolSessionFor(ctx, task.ref())
	if err != nil {
		return err
	}
	answer := enginebridge.InteractionAnswer{ID: m.Question, Answers: map[string][]string{m.Question: {m.Text}}}
	if err := engine.AnswerQuestion(ctx, session.Run, answer); err != nil {
		return err
	}
	s.publish("steered", task, nil)
	return nil
}

// TellApp gives a message of the Host to the lasting session of an app while that works. One
// that rests hears what it needs from the notes in front of its next work. except is the task
// that knows already, or empty.
func (s *Service) TellApp(ctx context.Context, app, text, except string) error {
	engine, err := s.running()
	if err != nil {
		return err
	}
	var problems []error
	for _, task := range s.all() {
		if task.Place.App != app || task.Lead != "" || task.OneOff || task.Deleting || task.Replaced || task.ID == except {
			continue
		}
		problems = append(problems, func() error {
			task, release, err := s.give(ctx, "", task.ID)
			if err != nil {
				return err
			}
			defer release()
			status, _, err := s.status(ctx, engine, task, 0)
			if err != nil || (enginebridge.RunState{Execution: status.State}).Terminal() {
				return err
			}
			return s.deliver(ctx, engine, task, "", text)
		}())
	}
	return errors.Join(problems...)
}

// approve saves what a duty asks for before the agent can act on its work.
func (s *Service) approve(task Task, more Approval) error {
	if len(more.Duties) == 0 && !more.AskFirst {
		return nil
	}
	return s.change(task.ID, func(t *Task) { t.Add(more) })
}

// deliver returns once the message is in the engine's journal. asker is the chat that it is
// from, or empty for the Host.
func (s *Service) deliver(ctx context.Context, engine *cliagent.Engine, task Task, asker, text string) error {
	session, err := engine.Resume(ctx, task.ref())
	if err != nil {
		return err
	}
	// The notes of its place can have changed since the last message. Unreadable ones must
	// not hold up a correction, and the session still has those of before.
	if standing, err := s.standing(ctx, task); err != nil {
		slog.Warn("read the notes for a task", "task", task.ID, "error", err)
	} else if err := session.UpdateContext(ctx, enginebridge.SessionContext{Text: standing}); err != nil {
		return err
	}
	boundary, ok := session.(enginebridge.BoundarySession)
	if !ok {
		return enginebridge.NewError("unsupported", "this task cannot take messages")
	}
	if _, err := boundary.Deliver(ctx, input(task, asker, text)); err != nil {
		return err
	}
	s.publish("steered", task, nil)
	return nil
}

func input(task Task, asker, text string) enginebridge.Input {
	source := "task:" + task.ID
	if asker != "" && asker != task.Parent && task.Lead == "" {
		source = cliagent.AskedIn(asker) // It hears of the outcome too.
	}
	return enginebridge.Input{Observations: []enginebridge.Observation{{
		SourceRef: source, Author: enginebridge.Author{Kind: "user", Label: "Kami"},
		Content: []enginebridge.ContentBlock{{Type: "text", Text: text}},
	}}}
}

// standing is the text that a session keeps in front of all its messages.
func (s *Service) standing(ctx context.Context, task Task) (string, error) {
	lead := fmt.Sprintf("You lead a task for Kami, the assistant of the person this work is for. Your job: %s. "+
		"Do the work, check the result, and end with a message that says what you did and found, and what is left. Kami reads only that last message.", task.Job)
	if task.OneOff {
		lead = "You do one step of a workflow for Kami, the assistant of the person this work is for. Do the work and check it. " +
			"Only your last message is read, so it must hold the whole result, in the form that the step asks for."
	}
	if task.Lead != "" {
		lead = helperLead(task, s.get(task.Lead))
	}
	parts := []string{lead}
	if task.Lead == "" && !task.OneOff {
		parts = append(parts, orchestrating, "Use ask_kami only for what you cannot find out or decide yourself, and go on with what does not depend on the answer.")
	}
	parts = append(parts, amongAgents)
	if task.Worktree != nil {
		parts = append(parts, fmt.Sprintf("You work in a Git worktree of your own, on the branch %s. Commit your work there. Other tasks can be at work in the repository's main folder, so leave that alone.", task.Worktree.Branch))
	}
	if s.Context != nil {
		notes, err := s.Context(ctx, task)
		if err != nil {
			return "", fmt.Errorf("read the notes for this task: %w", err)
		}
		if notes = strings.TrimSpace(notes); notes != "" {
			parts = append(parts, notes)
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

// Stop ends what a task and its helpers are doing, and closes their CLIs. A later message
// continues it.
func (s *Service) Stop(ctx context.Context, caller, id string) error {
	engine, err := s.running()
	if err != nil {
		return err
	}
	task, err := s.find(ctx, caller, id)
	if err != nil {
		return err
	}
	if err := s.halt(ctx, engine, task); err != nil {
		return err
	}
	return s.stopHelpers(ctx, engine, s.helpersOf(task.ID), s.halt)
}

// halt is for work that somebody stopped, so what it asked the owner for is taken back.
func (s *Service) halt(ctx context.Context, engine *cliagent.Engine, task Task) error {
	if err := s.rest(ctx, engine, task); err != nil {
		return err
	}
	return s.withdraw(task, "The task was stopped.")
}

// rest ends what an agent does and closes its CLI.
func (s *Service) rest(ctx context.Context, engine *cliagent.Engine, task Task) error {
	session, err := engine.Resume(ctx, task.ref())
	if err != nil {
		return err
	}
	view, err := engine.View(ctx, task.ref(), 0)
	if err != nil {
		return err
	}
	for _, run := range view.Runs {
		if !run.State.Terminal() {
			if err := session.Cancel(ctx, run.Ref); err != nil {
				return err
			}
		}
	}
	return engine.Rest(ctx, task.ref())
}

func (s *Service) withdraw(task Task, why string) error {
	if s.Withdraw == nil {
		return nil
	}
	return s.Withdraw(task.ID, why)
}

// Delete stops a task and removes its session. It returns the worktree if that stays,
// because it has work that is nowhere else.
func (s *Service) Delete(ctx context.Context, caller, id string) (kept *Worktree, err error) {
	engine, err := s.running()
	if err != nil {
		return nil, err
	}
	if _, err := s.find(ctx, caller, id); err != nil {
		return nil, err
	}
	return s.remove(ctx, engine, id)
}

// DeleteChat deletes the tasks that report to a chat, when the chat is deleted.
func (s *Service) DeleteChat(ctx context.Context, chat string) (kept []Worktree, err error) {
	engine, err := s.running()
	if err != nil {
		return nil, err
	}
	if chat == "" {
		return nil, invalid("a chat is required")
	}
	var problems []error
	for _, task := range s.all() {
		if task.Parent != chat {
			continue
		}
		s.mu.Lock()
		e := s.tasks[task.ID]
		s.mu.Unlock()
		if e == nil {
			continue
		}
		select {
		case <-e.ready:
		case <-ctx.Done():
			return kept, ctx.Err()
		}
		worktree, err := s.remove(ctx, engine, task.ID)
		if worktree != nil {
			kept = append(kept, *worktree)
		}
		problems = append(problems, err)
	}
	return kept, errors.Join(problems...)
}

// remove can be repeated after it has failed or the Host has stopped.
func (s *Service) remove(ctx context.Context, engine *cliagent.Engine, id string) (kept *Worktree, err error) {
	s.mu.Lock()
	e := s.tasks[id]
	s.mu.Unlock()
	if e == nil {
		return nil, nil
	}
	if err := s.change(id, func(t *Task) { t.Deleting = true }); err != nil {
		return nil, err
	}
	s.mu.Lock()
	task := e.task.clone()
	s.mu.Unlock()
	if err := engine.DeleteScope(ctx, task.scope()); err != nil {
		return nil, err
	}
	// Its helpers go first, because the work of one can be merged into its worktree.
	if err := s.removeHelpers(ctx, engine, id); err != nil {
		return nil, err
	}
	if task.Lead != "" {
		err := engine.HelperRests(ctx, Task{ID: task.Lead}.ref(), id)
		if err != nil && enginebridge.Code(err) != driver.SessionMissing {
			return nil, err
		}
	}
	if err := s.withdraw(task, "The task was deleted."); err != nil {
		return nil, err
	}
	// The engine knows only the session's own folder, not the temporary one outside it.
	if err := (cliagents.Environments{Folders: s.Folders}).Remove(id); err != nil {
		slog.Warn("remove the files of a task", "task", id, "error", err)
	}
	if task.Worktree != nil {
		stays, err := s.dropWorktree(ctx, task)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			slog.Warn("remove the worktree of a task", "task", id, "error", err)
		}
		if stays {
			kept = task.Worktree
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tasks, id)
	if err := writeTasks(s.path, s.allLocked()); err != nil {
		s.tasks[id] = e
		return kept, err
	}
	return kept, nil
}

// Forget takes out of the tasks' names what the owner had Kami forget. Their sessions are
// the engine's; see Engine.ForgetSessions.
func (s *Service) Forget(match func(string) bool) error {
	for _, task := range s.all() {
		job, description, name := match(task.Job), match(task.Description), match(task.Name)
		if !job && !description && !name {
			continue
		}
		if err := s.change(task.ID, func(t *Task) {
			if job {
				t.Job = "General assistant"
			}
			if name {
				t.Name = "Helper " + t.ID[:8]
			}
			if description {
				t.Description = "[" + sessionformat.ForgottenText + "]"
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

// Agent is who works on a task.
type Agent struct {
	CLI     string `json:"cli"`
	Account string `json:"account"` // its id
	Name    string `json:"name"`    // of the account
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
}

func agentOf(picked cliagents.Picked, effort string) Agent {
	return Agent{CLI: string(picked.Account.CLI), Account: picked.Account.ID, Name: picked.Account.Name, Model: picked.Model, Effort: effort}
}

// Status is a task as it is now.
type Status struct {
	Task  Task   `json:"task"`
	Agent *Agent `json:"agent,omitempty"` // nil while none has been chosen
	// State is queued, running, waiting, completed, failed or cancelled.
	State      string                     `json:"state"`
	Step       string                     `json:"step,omitempty"` // the last tool that it started
	Since      time.Time                  `json:"since,omitzero"` // when the current or last work was asked for
	Background int                        `json:"background,omitempty"`
	Questions  []enginebridge.Interaction `json:"questions,omitempty"`
	Failure    *enginebridge.Error        `json:"failure,omitempty"`
	Helpers    []Status                   `json:"helpers,omitempty"` // of List and Read
}

// Detail is a Status with what the agent has said and changed.
type Detail struct {
	Status
	Messages []string                  `json:"messages,omitempty"`
	Result   *enginebridge.FinalOutput `json:"result,omitempty"` // of a completed task
	// Changed are the files that differ in its folder. Tasks can share one, so without a
	// worktree some may be the work of others.
	Changed      []string `json:"changed,omitempty"`
	ChangedError string   `json:"changedError,omitempty"`
	// Talk is what the agents of the task told each other, and those of other tasks, the
	// oldest first. The user did not say any of it.
	Talk []Spoken `json:"talk,omitempty"`
}

// List returns the tasks that a chat may direct, the oldest first, or all for the Host.
func (s *Service) List(ctx context.Context, caller string) ([]Status, error) {
	engine, err := s.running()
	if err != nil {
		return nil, err
	}
	list := []Status{}
	for _, task := range s.all() {
		if task.Deleting || task.Lead != "" || caller != "" && !task.belongs(caller) {
			continue
		}
		status, _, err := s.status(ctx, engine, task, 0)
		if err != nil {
			return nil, err
		}
		if status.Helpers, err = s.helperStatus(ctx, engine, task.ID); err != nil {
			return nil, err
		}
		list = append(list, status)
	}
	return list, nil
}

func (s *Service) status(ctx context.Context, engine *cliagent.Engine, task Task, messages int) (Status, cliagent.View, error) {
	status := Status{Task: task, State: "queued", Since: task.CreatedAt}
	view, err := engine.View(ctx, task.ref(), messages)
	if enginebridge.Code(err) == driver.SessionMissing {
		return status, view, nil // It is being started, or was deleted a moment ago.
	}
	if err != nil {
		return status, view, err
	}
	if view.Picked != nil {
		agent := agentOf(*view.Picked, view.Effort)
		status.Agent = &agent
	}
	status.Questions, status.Background = view.Questions, view.Background
	if run := current(view.Runs); run != nil {
		status.State, status.Since, status.Step, status.Failure = run.State.Execution, run.At, run.Step, run.State.Failure
	}
	return status, view, nil
}

// current is the run that says how a task is doing: one that goes on, or else the last.
func current(runs []cliagent.RunView) *cliagent.RunView {
	for _, state := range []string{"running", "waiting", "queued"} {
		for i := range runs {
			if runs[i].State.Execution == state {
				return &runs[i]
			}
		}
	}
	if len(runs) == 0 {
		return nil
	}
	return &runs[len(runs)-1]
}

const (
	shownMessages = 20
	shownMessage  = 4 << 10
)

// Read returns a task with its last messages, changed files and result.
func (s *Service) Read(ctx context.Context, caller, id string) (Detail, error) {
	engine, err := s.running()
	if err != nil {
		return Detail{}, err
	}
	task, err := s.find(ctx, caller, id)
	if err != nil {
		return Detail{}, err
	}
	detail, err := s.detail(ctx, engine, task)
	if err != nil {
		return Detail{}, err
	}
	if detail.Helpers, err = s.helperStatus(ctx, engine, task.ID); err != nil {
		return Detail{}, err
	}
	detail.Talk, err = s.talk(ctx, engine, task.ID)
	return detail, err
}

func (s *Service) detail(ctx context.Context, engine *cliagent.Engine, task Task) (Detail, error) {
	status, view, err := s.status(ctx, engine, task, shownMessages)
	if err != nil {
		return Detail{}, err
	}
	detail := Detail{Status: status}
	for _, message := range view.Messages {
		if len(message) > shownMessage {
			message = strings.ToValidUTF8(message[:shownMessage], "") + "…"
		}
		detail.Messages = append(detail.Messages, message)
	}
	if run := current(view.Runs); run != nil {
		detail.Result = run.Output
	}
	detail.Changed, err = s.changed(ctx, task)
	if ctx.Err() != nil {
		return Detail{}, ctx.Err()
	}
	if err != nil {
		detail.ChangedError = err.Error()
	}
	return detail, nil
}
