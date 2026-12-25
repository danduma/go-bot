package cliagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"kami/enginebridge"
	"kami/harness/clock"
	sessionformat "kami/harness/session"
	"kami/internal/cliagents/driver"
	"kami/internal/localstate"
)

// A CLI keeps its own copy of a conversation, so what the owner has Kami forget cannot
// be cut out of it. The task goes on in a new conversation, which begins with what is
// left of Kami's record, and the CLI deletes the old one.

const afterForgetting = "The owner had Kami forget something, so this task goes on in a new conversation. What was removed is not important for it: do not guess it or ask about it."

// retryCopies is how long a CLI that could not delete a conversation is left alone.
const retryCopies = 15 * time.Minute

// nativeCopy is a conversation in the folder of an account.
type nativeCopy struct {
	Account   string `json:"account"`
	SessionID string `json:"sessionId"`
}

// MatchSessions lists the sessions whose journal, or a tool result saved beside it, has
// a text for which match is true. It changes nothing.
func (e *Engine) MatchSessions(ctx context.Context, match func(text string) bool) ([]string, error) {
	var found []string
	var problems []error
	for _, s := range e.list() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		holds, err := s.holds(match)
		if err != nil {
			problems = append(problems, fmt.Errorf("task %s: %w", s.ref.Handle, err))
		}
		if holds {
			found = append(found, s.ref.Handle)
		}
	}
	slices.Sort(found)
	return found, errors.Join(problems...)
}

func (s *session) holds(match func(string) bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleted {
		return false, nil
	}
	seen, found := map[string]bool{}, false // Each row repeats the texts of those before it.
	look := func(text string) string {
		if !found && text != "" && !seen[text] {
			seen[text] = true
			found = match(text)
		}
		return text
	}
	err := s.rows(func(row record) bool {
		if row.State.change(look); row.Event != nil {
			changeEvent(*row.Event, look)
		}
		return !found
	})
	if found || err != nil {
		return found, err
	}
	results, err := s.results(match)
	return len(results) > 0, err
}

// rows goes through the journal for as long as visit returns true.
func (s *session) rows(visit func(record) bool) error {
	data, err := os.ReadFile(filepath.Join(s.folder(), "journal.jsonl"))
	if err != nil {
		return err
	}
	for line := range bytes.Lines(data) {
		var row record
		if err := json.Unmarshal(line, &row); err != nil {
			return err
		}
		if !visit(row) {
			return nil
		}
	}
	return nil
}

// results are the files with long tool results that hold a match. Other files there are
// attachments, which are the owner's.
func (s *session) results(match func(string) bool) ([]string, error) {
	folder := filepath.Join(s.folder(), "files")
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var found []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), "tool-output-") {
			continue
		}
		path := filepath.Join(folder, entry.Name())
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			err = errors.Join(err, readErr)
		} else if match(string(data)) {
			found = append(found, path)
		}
	}
	return found, err
}

// ForgetSessions takes out what match finds. No model request after it uses the old
// conversations of these sessions, also not after a restart. Those of pending ones are
// deleted when the model has written the answer it is at, or as soon as the CLI can.
func (e *Engine) ForgetSessions(ctx context.Context, handles []string, match func(text string) bool) (removed, pending []string, err error) {
	type marked struct {
		session  *session
		detached <-chan struct{}
		problem  error
	}
	var all []marked
	for _, handle := range handles {
		e.mu.Lock()
		s := e.sessions[handle]
		e.mu.Unlock()
		if s == nil {
			continue
		}
		// Mark all of them first, so that none goes on while another is being closed.
		detached, problem := s.forget(match)
		if problem != nil {
			err = errors.Join(err, fmt.Errorf("task %s: %w", handle, problem))
		}
		if detached != nil {
			all = append(all, marked{s, detached, problem})
		}
	}
	for _, m := range all {
		handle := m.session.ref.Handle
		if m.session.answering() {
			pending = append(pending, handle)
			continue
		}
		select {
		case <-m.detached:
		case <-m.session.done: // The Host stops. It goes on when it starts again.
			pending = append(pending, handle)
			continue
		case <-ctx.Done():
			pending, err = append(pending, handle), errors.Join(err, ctx.Err())
			continue
		}
		if problem := m.session.deleteCopies(ctx); problem != nil {
			pending, err = append(pending, handle), errors.Join(err, fmt.Errorf("task %s: %w", handle, problem))
			continue
		}
		if m.problem != nil {
			pending = append(pending, handle)
			continue
		}
		removed = append(removed, handle)
	}
	return removed, pending, err
}

// forget cuts Kami's record and gives up the conversation. The channel closes when no
// process has it any more; it is nil for a session that was deleted.
func (s *session) forget(match func(string) bool) (<-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleted {
		return nil, nil
	}
	s.forgets = append(s.forgets, match)
	// The shortened text of a tool call is in the transcript, and only its event has the
	// rest. After this the events are gone.
	var ends []string // each such text and what replaces it
	err := s.rows(func(row record) bool {
		if row.Event != nil {
			if text := cutEnd(*row.Event, match); text != row.Event.Text {
				ends = append(ends, row.Event.Text, text)
			}
		}
		return true
	})
	replace := strings.NewReplacer(ends...)
	s.data.change(func(text string) string { return s.cut(replace.Replace(text)) })
	s.data.Dispose = append(s.data.Dispose, s.data.Copies...)
	s.data.Copies = nil
	s.data.SessionID = ""
	s.data.ContextPending = false // A new conversation begins with the current instructions.
	s.data.Forgetting = true
	s.atTool = s.atTool || len(s.tools) > 0
	if s.detached == nil {
		s.detached = make(chan struct{})
	}
	results, readErr := s.results(match)
	err = errors.Join(err, readErr)
	for _, path := range results {
		err = errors.Join(err, os.Remove(path))
	}
	err = errors.Join(err, s.rewrite("forgotten"))
	s.nudge()
	return s.detached, err
}

// answering tells whether a model is writing an answer to a request of before.
func (s *session) answering() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.Forgetting && s.turnLive && !s.atTool
}

// rewrite replaces the journal, whose earlier rows still have what was cut.
func (s *session) rewrite(kind string) error {
	row, err := json.Marshal(record{Kind: kind, State: s.data})
	if err != nil {
		return err
	}
	return localstate.WritePrivate(filepath.Join(s.folder(), "journal.jsonl"), append(row, '\n'))
}

// keep remembers a conversation that a CLI has begun, so that it can be deleted.
func (s *session) keep(id string) {
	if id == "" || s.data.Picked == nil {
		return
	}
	copies := &s.data.Copies
	if s.data.Forgetting {
		copies = &s.data.Dispose
	}
	if known := (nativeCopy{s.data.Picked.Account.ID, id}); !slices.Contains(*copies, known) {
		*copies = append(*copies, known)
	}
}

// detach ends the process that has the old conversation. A model may finish the answer
// that it is writing; the turn stops where the next request would follow. It reports
// whether the session can go on.
func (s *session) detach() bool {
	if s.turnLive && !s.atTool {
		return false
	}
	s.closeConnection() // Stops and messages can arrive meanwhile.
	if s.life.Err() != nil {
		return false
	}
	s.turnLive, s.currentTurn, s.pendingEnd = false, "", nil
	s.tools, s.atTool, s.forgets = nil, false, nil
	s.recover, s.data.BudgetPaused, s.data.Shutdown = false, false, false
	s.release()
	s.stopRuns()

	background := s.data.Background
	s.data.Background = 0
	// The answer to an open question names it only by its ID.
	for id, question := range s.data.Questions {
		s.data.Transcript = append(s.data.Transcript, "Question to Kami, id "+id+": "+strings.TrimSpace(question.Title+"\n"+question.Detail))
	}
	waits := s.pausedByTask()
	var primary *run
	for _, r := range s.data.Runs {
		if !r.State.Terminal() && r.Sent && r.Follows == "" && (r.State.Execution != "waiting" || background > 0 && !waits) {
			primary = r
			break
		}
	}
	switch {
	case primary != nil:
		reason := afterForgetting
		if background > 0 {
			reason += " Background commands were stopped; restart only what is still needed."
		}
		s.handover(primary, reason)
		s.data.Handover = false
	case len(s.data.Transcript) > 0:
		s.data.Handover = true
	}
	if primary == nil && background > 0 {
		s.backgroundStopped("Background commands stopped, because their task goes on in a new conversation.")
	}
	s.data.Forgetting = false
	if s.detached != nil {
		close(s.detached)
		s.detached = nil
	}
	if err := s.save("conversation.left", true); err != nil {
		return false
	}
	s.disposeLater()
	return true
}

// disposeLater deletes the old conversations without holding up the session.
func (s *session) disposeLater() {
	if len(s.data.Dispose) == 0 || s.data.Forgetting || clock.Now().Before(s.nextDispose) {
		return
	}
	s.nextDispose = clock.Now().Add(retryCopies)
	s.engine.wg.Go(func() {
		if err := s.deleteCopies(s.life); err != nil && s.life.Err() == nil {
			slog.Warn("delete the old conversations of a task", "task", s.ref.Handle, "error", err)
		}
	})
}

func (s *session) deleteCopies(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.life, cancel)()
	s.disposing.Lock()
	defer s.disposing.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.Forgetting {
		return nil // Its process is there again. The session deletes them when that has ended.
	}
	var problems []error
	for _, old := range slices.Clone(s.data.Dispose) {
		s.mu.Unlock()
		err := s.engine.Backend.Forget(ctx, old.Account, old.SessionID)
		s.mu.Lock()
		if s.deleted {
			return nil
		}
		if err == nil {
			s.data.Dispose = slices.DeleteFunc(s.data.Dispose, func(other nativeCopy) bool { return other == old })
			err = s.save("conversation.deleted", true)
		}
		if err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

// ToolReturned records what one of Kami's tools told a worker. The CLIs report results
// shortened or not at all, but their conversations have them whole.
func (e *Engine) ToolReturned(token, text string) {
	for _, s := range e.list() {
		s.mu.Lock()
		if s.data.Token == token && !s.deleted {
			_ = s.record("kami.tool", &driver.Event{Kind: driver.ToolEnded, Text: s.cut(text)}, true)
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	}
}

// cut takes out what is being forgotten. An answer from before can still say it.
func (s *session) cut(text string) string {
	for _, match := range s.forgets {
		text = cutText(text, match)
	}
	return text
}

// forgotten tells whether a text has something of what is being forgotten.
func (s *session) forgotten(text string) bool {
	return slices.ContainsFunc(s.forgets, func(match func(string) bool) bool { return match(text) })
}

// cutEnd returns the text of an event without a sentence that match finds only in the
// whole of it. The start of a phrase can stand at the end of a shortened text.
func cutEnd(ev driver.Event, match func(string) bool) string {
	head, shortened := strings.CutSuffix(ev.Text, "…")
	if !shortened || !strings.HasPrefix(ev.Whole, head) || strings.HasPrefix(ev.Whole, ev.Text) {
		return ev.Text
	}
	left := cutText(ev.Whole, match)
	if strings.HasPrefix(left, head) {
		return ev.Text
	}
	same := 0
	for same < min(len(left), len(head)) && left[same] == head[same] {
		same++
	}
	for same > 0 && !utf8.RuneStart(head[same]) {
		same--
	}
	return head[:same] + "[" + sessionformat.ForgottenText + "]"
}

var sentence = regexp.MustCompile(`[.!?]["')\]]*\s+`)

// cutText puts a note in place of each sentence that match finds.
func cutText(text string, match func(string) bool) string {
	if text == "" || !match(text) {
		return text
	}
	const note = "[" + sessionformat.ForgottenText + "]"
	var out strings.Builder
	noted := false
	add := func(part string) {
		if !match(part) {
			out.WriteString(part)
			noted = noted && strings.TrimSpace(part) == ""
			return
		}
		if !noted {
			out.WriteString(note + part[len(strings.TrimRight(part, " \t\r\n")):])
		}
		noted = true
	}
	for line := range strings.Lines(text) {
		from := 0
		for _, at := range sentence.FindAllStringIndex(line, -1) {
			add(line[from:at[1]])
			from = at[1]
		}
		if from < len(line) {
			add(line[from:])
		}
	}
	if left := out.String(); !match(left) {
		return left
	}
	return note // It goes over the end of a sentence or line.
}

// change replaces every text that a model wrote or can come to read. Names of folders,
// files and accounts stay as they are.
func (p *projection) change(with func(string) string) {
	p.Context, p.Options.Context.Text = with(p.Context), with(p.Options.Context.Text)
	for i, text := range p.Transcript {
		p.Transcript[i] = with(text)
	}
	for _, r := range p.Runs {
		r.Message.Text, r.Text = with(r.Message.Text), with(r.Text)
		if r.Peer != nil {
			r.Peer.Text, r.Peer.Name = with(r.Peer.Text), with(r.Peer.Name)
		}
		for i, text := range r.Tools {
			r.Tools[i] = with(text)
		}
		changeOutput(&r.Output, with)
		changeFailure(r.State.Failure, with)
	}
	for id, question := range p.Questions {
		changeQuestion(&question, with)
		p.Questions[id] = question
	}
	for i := range p.Notices {
		notice := &p.Notices[i].Notice
		if notice.Question != nil {
			changeQuestion(notice.Question, with)
		}
		if notice.Output != nil {
			changeOutput(notice.Output, with)
		}
		changeFailure(notice.Failure, with)
	}
}

func changeOutput(output *enginebridge.FinalOutput, with func(string) string) {
	for i := range output.Content {
		output.Content[i].Text = with(output.Content[i].Text)
	}
}

func changeFailure(failure *enginebridge.Error, with func(string) string) {
	if failure != nil {
		failure.Message = with(failure.Message)
	}
}

func changeQuestion(question *enginebridge.Interaction, with func(string) string) {
	question.Title, question.Detail = with(question.Title), with(question.Detail)
	for i := range question.Questions {
		q := &question.Questions[i]
		q.Header, q.Text = with(q.Header), with(q.Text)
		for at := range q.Options {
			q.Options[at].Label, q.Options[at].Description = with(q.Options[at].Label), with(q.Options[at].Description)
		}
	}
}

func changeEvent(event driver.Event, with func(string) string) driver.Event {
	event.Text, event.Label, event.Whole = with(event.Text), with(event.Label), with(event.Whole)
	if event.Failure != nil {
		failure := *event.Failure
		changeFailure(&failure, with)
		event.Failure = &failure
	}
	return event
}
