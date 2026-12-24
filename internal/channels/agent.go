package channels

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/harness/clock"
)

const (
	// silent is what the agent answers when it has nothing to say.
	silent = "NO_REPLY"
	// background bounds the unaddressed messages that one turn receives.
	background = 60
	// opening bounds the earlier messages that a new session receives.
	opening = 40
	// attempts bounds how often a failing turn is repeated before Kami says so.
	attempts = 5
)

func (s *Service) wake(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	if w := s.workers[id]; w != nil {
		w.again = true
		return
	}
	w := &worker{}
	s.workers[id] = w
	s.wait.Go(func() {
		for {
			s.work(id)
			s.mu.Lock()
			if !w.again || s.ctx.Err() != nil {
				delete(s.workers, id)
				s.mu.Unlock()
				return
			}
			w.again = false
			s.mu.Unlock()
		}
	})
}

// work runs the agent for one channel until no message waits for an answer.
func (s *Service) work(id string) {
	for failures := 0; s.ctx.Err() == nil; {
		ch, err := s.store.channel(id)
		if errors.Is(err, ErrNotFound) {
			return
		}
		more := true
		if err == nil {
			if ch.run != nil {
				err = s.follow(ch)
			} else {
				more, err = s.begin(ch)
			}
		}
		if err == nil {
			if failures = 0; !more {
				return
			}
			continue
		}
		if s.ctx.Err() != nil {
			return
		}
		failures++
		s.options.Log.Warn("A channel turn failed", "channel", ch.Name, "error", s.options.Credentials.Redact(err.Error()), "attempt", failures)
		if failures >= attempts && ch.ID != "" {
			if err := s.abandon(ch, err); err != nil {
				s.options.Log.Error("Could not record a failed channel turn", "error", err)
			}
			failures = 0
			continue
		}
		if !sleep(s.ctx, s.backoff(nil, failures-1)) {
			return
		}
	}
}

func (s *Service) open(ch Channel) (enginebridge.Session, error) {
	c, err := s.store.connection(ch.ConnectionID)
	if err != nil {
		return nil, err
	}
	var id Identity
	if l := s.link(c.ID); l != nil {
		id, _ = l.about()
	}
	limits := s.limits(c.ID)
	people, err := s.people(ch.ID)
	if err != nil {
		return nil, err
	}
	return s.options.Open(s.ctx, ch, ch.session, enginebridge.SessionContext{Text: situation(c, ch, id, limits, people)})
}

// begin hands every new message to the agent if one of them is addressed to it.
func (s *Service) begin(ch Channel) (bool, error) {
	rows, err := s.store.unknown(ch.ID)
	if err != nil {
		return true, err
	}
	first := slices.IndexFunc(rows, func(m Message) bool { return m.addressed })
	if first < 0 {
		return false, nil
	}
	if !sleep(s.ctx, s.options.Settle) {
		return true, s.ctx.Err()
	}
	if rows, err = s.store.unknown(ch.ID); err != nil {
		return true, err
	}
	if first = slices.IndexFunc(rows, func(m Message) bool { return m.addressed }); first < 0 {
		return false, nil
	}
	current := &run{Thread: rows[first].replyThread, Owner: true}
	batch, skipped := []Message{}, []Message{}
	quiet := 0
	for i := len(rows) - 1; i >= 0; i-- {
		m := rows[i]
		switch {
		case m.addressed && m.replyThread != current.Thread:
			continue // Another thread gets its own turn and its own answer.
		case m.addressed:
			current.Owner = current.Owner && m.Role == roleOwner
			if current.ReplyTo == "" {
				current.ReplyTo = m.External
			}
		default:
			if quiet++; quiet > background {
				skipped = append(skipped, m)
				continue
			}
		}
		batch = append(batch, m)
	}
	slices.Reverse(batch)
	if ch.reset {
		ch.session = nil
	}
	if ch.session == nil {
		earlier, err := s.store.recent(ch.ID, batch[0].Seq, opening)
		if err != nil {
			return true, err
		}
		batch = append(earlier, batch...)
	}
	session, err := s.open(ch)
	if err != nil {
		return true, err
	}
	// Record the handover first. If the Host stops in between, the messages are
	// reported as interrupted instead of being acted on twice.
	ref := session.Ref()
	if _, err = s.store.updateChannel(ch.ID, func(tx *sql.Tx, c *Channel) error {
		c.run, c.session = current, &ref
		if c.reset == ch.reset {
			c.reset = false
		}
		for _, m := range append(batch, skipped...) {
			if _, err := tx.Exec("UPDATE messages SET known=1 WHERE seq=?", m.Seq); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return true, err
	}
	input := enginebridge.Input{Observations: []enginebridge.Observation{}}
	for _, m := range batch {
		input.Observations = append(input.Observations, observation(m, current.Thread))
	}
	run, err := session.Submit(s.ctx, input)
	if err != nil {
		if s.ctx.Err() != nil {
			return true, err // The next start reports the interruption.
		}
		failure := enginebridge.Failure(err, "submission_unconfirmed", "")
		if !failure.Rejected {
			return true, nil // follow reports the interruption.
		}
		_, e := s.store.updateChannel(ch.ID, func(tx *sql.Tx, c *Channel) error {
			c.run = nil
			return enqueue(tx, ch.ConnectionID, ch.ID, outgoing{id: uuid.NewString(), Thread: current.Thread, ReplyTo: current.ReplyTo, Notice: true, Text: "I couldn't read that message."})
		})
		s.flush(ch.ConnectionID)
		return true, e
	}
	_, err = s.store.updateChannel(ch.ID, func(_ *sql.Tx, c *Channel) error {
		if c.run != nil {
			c.run.Ref = &run
		}
		return nil
	})
	return true, err
}

func observation(m Message, thread string) enginebridge.Observation {
	author := enginebridge.Author{ID: m.SenderID, Kind: "user", Label: m.SenderName, Role: m.Role}
	switch m.Role {
	case roleBot:
		author.Kind = "bot"
	case roleSelf:
		author = enginebridge.Author{Kind: "assistant", Label: "You (Kami)", Role: roleSelf}
	}
	o := enginebridge.Observation{SourceRef: "message " + strconv.FormatInt(m.Seq, 10), At: m.At.Format(time.RFC3339), Author: author, Content: []enginebridge.ContentBlock{}}
	text := m.Text
	if m.Thread != "" && m.Thread != thread {
		text = "[in another thread] " + text
	}
	if m.addressed {
		text = "[addressed to you] " + text
	}
	o.Content = append(o.Content, enginebridge.ContentBlock{Type: "text", Text: text})
	for i := range m.Files {
		kind := "file"
		if picture(m.Files[i].MediaType) {
			kind = "image"
		}
		o.Content = append(o.Content, enginebridge.ContentBlock{Type: kind, Resource: &m.Files[i]})
	}
	return o
}

// follow observes a run until it ends and then sends its answer.
func (s *Service) follow(ch Channel) error {
	if ch.run.Ref == nil {
		return s.settle(ch, "I was interrupted while reading this. Please send it again.")
	}
	session, err := s.open(ch)
	if err != nil {
		return err
	}
	typed := time.Time{}
	for {
		state, err := session.Inspect(s.ctx, *ch.run.Ref)
		if err != nil {
			return err
		}
		if s.takeStop(ch.ID) && !state.Terminal() {
			if err := session.Cancel(s.ctx, *ch.run.Ref); err != nil {
				return err
			}
		}
		switch state.Execution {
		case "completed":
			out, err := session.Result(s.ctx, *ch.run.Ref)
			if err != nil {
				return err
			}
			text := []string{}
			for _, block := range out.Content {
				if block.Type == "text" {
					text = append(text, block.Text)
				}
			}
			return s.settle(ch, strings.Join(text, "\n\n"))
		case "cancelled":
			return s.settle(ch, "Stopped.")
		case "failed":
			return s.fail(ch, state.Failure)
		case "waiting_input":
			if err := s.relay(&ch, session); err != nil {
				return err
			}
		default:
			if time.Since(typed) > 5*time.Second && (ch.Kind == private || ch.Reply != All) {
				typed = time.Now()
				s.typing(ch)
			}
		}
		if !sleep(s.ctx, s.options.Poll) {
			return s.ctx.Err()
		}
	}
}

// typing shows that an answer is coming, where the service can show that.
func (s *Service) typing(ch Channel) {
	l := s.link(ch.ConnectionID)
	if l == nil {
		return
	}
	l.mu.Lock()
	adapter, connected := l.adapter, l.status == "connected"
	l.mu.Unlock()
	if connected {
		ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
		defer cancel()
		adapter.Typing(ctx, ch.Chat, ch.run.Thread)
	}
}

func (s *Service) takeStop(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	stop := s.stops[id]
	delete(s.stops, id)
	return stop
}

// settle ends the run and queues its answer in one transaction.
func (s *Service) settle(ch Channel, text string) error {
	key := ch.ID
	if ch.run.Ref != nil {
		key = ch.run.Ref.Handle
	} else {
		key = uuid.NewString()
	}
	s.takeStop(ch.ID)
	limit := s.limits(ch.ConnectionID).Text
	_, err := s.store.updateChannel(ch.ID, func(tx *sql.Tx, c *Channel) error {
		c.run = nil
		if _, err := tx.Exec("UPDATE messages SET asks='' WHERE asks!='' AND json_extract(asks,'$.channel')=?", ch.ID); err != nil {
			return err
		}
		if quiet(text) {
			return nil
		}
		for i, part := range split(text, limit) {
			row := outgoing{id: uuid.NewSHA1(uuid.NameSpaceOID, []byte(key+"/"+strconv.Itoa(i))).String(), Thread: ch.run.Thread, Text: part, Notice: ch.run.Ref == nil}
			if i == 0 {
				row.ReplyTo = ch.run.ReplyTo
			}
			if err := enqueue(tx, ch.ConnectionID, ch.ID, row); err != nil {
				return err
			}
		}
		return nil
	})
	s.flush(ch.ConnectionID)
	return err
}

func quiet(text string) bool {
	text = strings.Trim(strings.TrimSpace(text), "`*.\"")
	return text == "" || strings.EqualFold(text, silent)
}

// fail tells the owner what went wrong. Other people only learn that it did.
func (s *Service) fail(ch Channel, failure *enginebridge.Error) error {
	detail := "The agent could not finish this request."
	if failure != nil && failure.Message != "" {
		detail = failure.Message
	}
	if ch.Kind == private && ch.Owner {
		return s.settle(ch, "I couldn't finish this. "+detail)
	}
	if target, err := s.ownerChat(ch.ConnectionID); err == nil && target != nil {
		if err := enqueue(s.store.db, target.ConnectionID, target.ID, outgoing{id: uuid.NewString(), Notice: true, Text: fmt.Sprintf("I couldn't answer someone in %q. %s", ch.Name, detail)}); err != nil {
			return err
		}
		s.flush(target.ConnectionID)
	}
	return s.settle(ch, "Sorry, I couldn't finish that.")
}

// abandon gives up on a turn that keeps failing, so later messages get theirs.
func (s *Service) abandon(ch Channel, cause error) error {
	failure := enginebridge.Failure(cause, "channel_unavailable", "The agent could not be started.")
	if ch.run == nil {
		rows, err := s.store.unknown(ch.ID)
		if err != nil {
			return err
		}
		ch.run = &run{}
		if i := slices.IndexFunc(rows, func(m Message) bool { return m.addressed }); i >= 0 {
			ch.run.Thread, ch.run.ReplyTo = rows[i].replyThread, rows[i].External
		}
		if _, err := s.store.db.Exec("UPDATE messages SET known=1 WHERE channel=?", ch.ID); err != nil {
			return err
		}
	} else if _, err := s.store.updateChannel(ch.ID, func(_ *sql.Tx, c *Channel) error { c.reset = true; return nil }); err != nil {
		return err
	}
	return s.fail(ch, failure)
}

// relay passes questions and approvals of a run to the owner, in private.
func (s *Service) relay(ch *Channel, session enginebridge.Session) error {
	pending, err := session.PendingInteractions(s.ctx, *ch.run.Ref)
	if err != nil {
		return err
	}
	for _, p := range pending {
		if slices.Contains(ch.run.Asked, p.ID) {
			continue
		}
		target := ch
		if !ch.Owner {
			if target, err = s.ownerChat(ch.ConnectionID); err != nil {
				return err
			}
		}
		if target == nil {
			ids := []string{}
			for _, q := range p.Questions {
				ids = append(ids, q.ID)
			}
			if err := refuse(s.ctx, session, *ch.run.Ref, p.ID, ids, "Not approved. The account owner cannot be reached from this channel."); err != nil {
				return err
			}
			continue
		}
		question := asks{Channel: ch.ID, Interaction: p.ID}
		lines := []string{}
		if target.ID != ch.ID {
			lines = append(lines, "In "+strconv.Quote(ch.Name)+":")
		}
		if p.Kind == "approval" {
			lines = append(lines, "Approval needed: "+p.Title)
		}
		if p.Detail != "" {
			lines = append(lines, strings.TrimSpace(p.Detail))
		}
		var choices []string
		for i, q := range p.Questions {
			labels := []string{}
			for _, o := range q.Options {
				labels = append(labels, o.Label)
			}
			question.Questions = append(question.Questions, ask{ID: q.ID, Options: labels, Multiple: q.Multiple})
			prefix := ""
			if len(p.Questions) > 1 {
				prefix = strconv.Itoa(i+1) + ". "
			} else if !q.Multiple {
				choices = labels
			}
			lines = append(lines, prefix+q.Text)
			for _, o := range q.Options {
				if o.Description != "" || len(p.Questions) > 1 || q.Multiple {
					lines = append(lines, "• "+strings.TrimSuffix(o.Label+": "+o.Description, ": "))
				}
			}
		}
		if len(p.Questions) > 1 {
			lines = append(lines, "Reply with one answer per line.")
		}
		// Everything is shown, in several messages if need be: what follows the
		// last one that fits could be the part the owner would have refused.
		parts := split(strings.Join(slices.DeleteFunc(lines, func(line string) bool { return line == "" }), "\n"), s.limits(target.ConnectionID).Text)
		rows := []outgoing{}
		for i, text := range parts {
			key := ch.run.Ref.Handle + "/" + p.ID
			row := outgoing{Text: text, Notice: target.ID != ch.ID}
			if i == len(parts)-1 {
				row.Choices, row.Asks = choices, &question
			} else {
				key += "/" + strconv.Itoa(i)
			}
			row.id = uuid.NewSHA1(uuid.NameSpaceOID, []byte(key)).String()
			if target.ID == ch.ID {
				row.Thread = ch.run.Thread
			}
			rows = append(rows, row)
		}
		updated, err := s.store.updateChannel(ch.ID, func(tx *sql.Tx, c *Channel) error {
			if c.run != nil {
				c.run.Asked = append(c.run.Asked, p.ID)
			}
			for _, row := range rows {
				if err := enqueue(tx, target.ConnectionID, target.ID, row); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		ch.run = updated.run
		s.flush(target.ConnectionID)
	}
	return nil
}

func refuse(ctx context.Context, session enginebridge.Session, run enginebridge.RunRef, interaction string, questions []string, reason string) error {
	answers := map[string][]string{}
	for _, id := range questions {
		answers[id] = []string{reason}
	}
	return session.Answer(ctx, run, enginebridge.InteractionAnswer{ID: interaction, Answers: answers})
}

// decline answers a question that the service would not show to the owner.
func (s *Service) decline(ctx context.Context, question asks) {
	err := func() error {
		ch, err := s.store.channel(question.Channel)
		if err != nil || ch.run == nil || ch.run.Ref == nil {
			return err
		}
		session, err := s.open(ch)
		if err != nil {
			return err
		}
		ids := []string{}
		for _, q := range question.Questions {
			ids = append(ids, q.ID)
		}
		return refuse(ctx, session, *ch.run.Ref, question.Interaction, ids, "Not approved. The question could not be shown to the account owner in this chat; suggest that they do this in Kami.")
	}()
	if err != nil {
		s.options.Log.Error("Could not withdraw a question that was not delivered", "error", err)
	}
}

// answer handles a message or a button that answers a question of a run.
func (s *Service) answer(ctx context.Context, ch Channel, in Incoming, owner bool) (bool, error) {
	var asked *asks
	external := in.ReplyTo
	if external != "" {
		var err error
		if asked, _, err = s.store.question(ch.ID, external); err != nil {
			return false, err
		}
	}
	if asked == nil && in.Choice == nil && ch.Kind == private && in.Text != "" {
		// An open question in a private chat takes the next message.
		err := s.store.db.QueryRow("SELECT external FROM messages WHERE channel=? AND asks!='' ORDER BY seq DESC LIMIT 1", ch.ID).Scan(&external)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err == nil {
			asked, _, err = s.store.question(ch.ID, external)
		}
		if err != nil {
			return false, err
		}
	}
	if asked == nil {
		return in.Choice != nil, nil
	}
	reply := func(text string) (bool, error) {
		thread := in.ReplyThread
		if thread == "" {
			thread = in.Thread
		}
		err := enqueue(s.store.db, ch.ConnectionID, ch.ID, outgoing{id: uuid.NewString(), Thread: thread, Notice: true, Text: text})
		s.flush(ch.ConnectionID)
		return true, err
	}
	if !owner {
		return in.Choice != nil, nil
	}
	text := in.Text
	if in.Choice != nil {
		if len(asked.Questions) != 1 || *in.Choice < 0 || *in.Choice >= len(asked.Questions[0].Options) {
			return true, nil
		}
		text = asked.Questions[0].Options[*in.Choice]
	}
	if text == "" {
		return false, nil
	}
	values, problem := parseAnswers(asked.Questions, text)
	if problem != "" {
		return reply(problem)
	}
	target, err := s.store.channel(asked.Channel)
	if err != nil || target.run == nil || target.run.Ref == nil {
		return reply("This question is no longer open.")
	}
	session, err := s.open(target)
	if err != nil {
		return false, err
	}
	answers := map[string][]string{}
	for i, q := range asked.Questions {
		answers[q.ID] = values[i]
	}
	if err := session.Answer(ctx, *target.run.Ref, enginebridge.InteractionAnswer{ID: asked.Interaction, Answers: answers}); err != nil {
		if ctx.Err() != nil {
			return false, err
		}
		return reply("This question is no longer open.")
	}
	return true, s.store.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE messages SET asks='' WHERE channel=? AND external=?", ch.ID, external); err != nil || in.Choice != nil {
			return err
		}
		_, err := addMessage(tx, ch.ID, Message{ID: uuid.NewString(), External: in.ID, Thread: in.Thread, SenderID: in.From.ID, SenderName: in.From.Name, Role: roleOwner, Text: in.Text, At: clock.Now()}, true, nil)
		return err
	})
}

// parseAnswers matches a reply to the questions of one message.
func parseAnswers(questions []ask, text string) ([][]string, string) {
	lines := []string{strings.TrimSpace(text)}
	if len(questions) > 1 {
		lines = slices.DeleteFunc(strings.Split(text, "\n"), func(line string) bool { return strings.TrimSpace(line) == "" })
		if len(lines) != len(questions) {
			return nil, fmt.Sprintf("Please answer all %d questions, one per line.", len(questions))
		}
	}
	out := [][]string{}
	for i, line := range lines {
		values := []string{option(questions[i].Options, strings.TrimSpace(line))}
		if questions[i].Multiple {
			parts := []string{}
			for _, part := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == '\n' }) {
				known := option(questions[i].Options, strings.TrimSpace(part))
				if !slices.Contains(questions[i].Options, known) {
					parts = nil
					break
				}
				if !slices.Contains(parts, known) {
					parts = append(parts, known)
				}
			}
			if len(parts) > 0 {
				values = parts
			}
		}
		out = append(out, values)
	}
	return out, ""
}

func option(options []string, value string) string {
	for _, o := range options {
		if strings.EqualFold(o, value) {
			return o
		}
	}
	if n, err := strconv.Atoi(strings.TrimSuffix(value, ".")); err == nil && n > 0 && n <= len(options) {
		return options[n-1]
	}
	return value
}

// Present sends files that a channel's agent showed. Repeating a key is safe.
func (s *Service) Present(channelID, key string, files []string) error {
	ch, err := s.store.channel(channelID)
	if err != nil {
		return err
	}
	thread := ""
	if ch.run != nil {
		thread = ch.run.Thread
	}
	rows := []outgoing{}
	for i, path := range files {
		rows = append(rows, outgoing{id: uuid.NewSHA1(uuid.NameSpaceOID, []byte("file/"+key+"/"+strconv.Itoa(i))).String(), Thread: thread, Path: path, FileName: filepath.Base(path)})
	}
	err = enqueue(s.store.db, ch.ConnectionID, ch.ID, rows...)
	s.flush(ch.ConnectionID)
	return err
}

// split cuts text at line or word ends into parts that a service accepts.
func split(text string, limit int) []string {
	out := []string{}
	for rest := strings.TrimSpace(text); rest != ""; {
		units, cut, space := 0, len(rest), 0
		for i, r := range rest {
			if units += max(utf16.RuneLen(r), 1); units > limit {
				cut = i
				break
			}
			if r == '\n' || r == ' ' && i-strings.LastIndexByte(rest[:i], '\n') > limit/2 {
				space = i
			}
		}
		if cut < len(rest) && space > 0 {
			cut = space
		}
		if part := strings.TrimSpace(rest[:cut]); part != "" {
			out = append(out, part)
		}
		rest = strings.TrimSpace(rest[cut:])
	}
	return out
}
