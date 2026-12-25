package driver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// openCodeError is a problem as OpenCode describes it.
type openCodeError struct {
	Type, Message string
	Status        int
	Response      struct{ Body string }
}

func (e *openCodeError) failure() error {
	if e == nil {
		return fail(ExecutionFailed, "OpenCode did not say what went wrong", nil)
	}
	code := ExecutionFailed
	switch about := strings.ToLower(e.Message + e.Response.Body); {
	case e.Type == "provider.auth":
		code = SignInNeeded
	case e.Type == "provider.rate-limit":
		code = RateLimited
	case e.Type == "provider.quota" || strings.HasPrefix(e.Type, "provider.") && strings.HasSuffix(e.Type, "-limit"):
		code = QuotaUsedUp // The limits have names, such as provider.go-limit.
	case e.Type == "provider.no-route" || e.Status == http.StatusNotFound || strings.Contains(about, "model_not_found"):
		code = ModelUnavailable
	case e.Type == "provider.transport" || e.Type == "provider.timeout":
		code = NetworkDown
	case e.Type == "provider.internal" || e.Status >= 500:
		code = Unavailable
	case strings.Contains(about, "context_length_exceeded") || strings.Contains(about, "maximum context length"):
		code = ContextFull
	}
	return fail(code, e.Message, nil)
}

type openCodeTokens struct {
	Input, Output, Reasoning int64
	Cache                    struct{ Read, Write int64 }
}

type openCodeText struct{ Text string }

func openCodeTexts(content []openCodeText) string {
	var texts []string
	for _, part := range content {
		if part.Text != "" {
			texts = append(texts, strings.TrimSuffix(part.Text, "\n"))
		}
	}
	return strings.Join(texts, "\n")
}

type openCodeExit struct{ Exit *int }

func (e openCodeExit) outcome() Outcome {
	if e.Exit != nil && *e.Exit != 0 {
		return Failed
	}
	return Completed
}

type openCodeJob struct{ ID, SessionID, Status, Title, Command string }

// openCodeMessage is an entry of the conversation. Turns end with one of the type idle.
type openCodeMessage struct {
	ID, Type, Text, Outcome string
	Error                   *openCodeError
	Time                    struct{ Streamed, Completed int64 }
	Tokens                  *openCodeTokens
	Content                 []struct {
		Type, Text, ID, Name string
		State                struct {
			Status   string
			Input    json.RawMessage // a string while it is being written
			Content  []openCodeText
			Metadata openCodeExit
			Error    *openCodeError
		}
	}
}

type openCodeItem struct {
	ID, Type string
	Payload  struct{ Text string }
}

// openCodePage is a part of the conversation.
type openCodePage struct {
	Data   []openCodeMessage
	Cursor struct{ Next string }
}

const openCodePageSize = 100

func (o *openCode) page(ctx context.Context, order string, limit int, cursor string) (openCodePage, error) {
	query := url.Values{"limit": {fmt.Sprint(limit)}}
	if cursor == "" {
		query.Set("order", order)
	} else {
		query.Set("cursor", cursor) // It knows the order.
	}
	var page openCodePage
	err := o.do(ctx, http.MethodGet, o.path("/message?"+query.Encode()), nil, &page)
	if len(page.Data) < limit {
		page.Cursor.Next = ""
	}
	return page, err
}

func (o *openCode) inbox(ctx context.Context) ([]openCodeItem, error) {
	var inbox struct{ Data []openCodeItem }
	err := o.do(ctx, http.MethodGet, o.path("/inbox"), nil, &inbox)
	return inbox.Data, err
}

// listen reads events for as long as the server lives. OpenCode does not repeat those that
// were missed while the stream was broken, so the conversation is read for what they said.
func (o *openCode) listen() {
	var broken time.Time // since when; zero while all is well
	for {
		err := o.stream(func() error {
			select {
			case <-o.connected:
				err := o.catchUp(o.life)
				if err == nil {
					broken = time.Time{}
				}
				return err
			default:
				close(o.connected)
				return nil
			}
		})
		if broken.IsZero() {
			broken = time.Now()
		}
		if o.life.Err() == nil && time.Since(broken) > rpcStart {
			o.session.mu.Lock()
			o.unreadable = o.session.secrets.shortened(fmt.Sprint(err))
			o.session.mu.Unlock()
			_ = o.Stop(nil)
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-o.life.Done():
			return
		}
	}
}

// stream reads events until the stream breaks. It calls begun when OpenCode has said that
// no event is missed from now on.
func (o *openCode) stream(begun func() error) error {
	response, err := o.request(o.life, http.MethodGet, "/api/event", nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	reader := bufio.NewReaderSize(response.Body, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return err
		}
		data, found := strings.CutPrefix(string(line), "data:")
		if !found {
			continue // Each event is on one line. The others are empty, or signs of life.
		}
		var event openCodeEvent
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return fmt.Errorf("read an event of OpenCode: %w", err)
		}
		if event.Type == "server.connected" {
			err = begun()
		} else {
			err = o.happened(event)
		}
		if err != nil {
			return err
		}
	}
}

type openCodeEvent struct {
	ID, Type string
	Data     json.RawMessage
}

// happened deals with one event. An error means that it could not be read.
func (o *openCode) happened(event openCodeEvent) error {
	var about struct {
		SessionID, InboxID, AssistantMessageID, ID string
		Info                                       struct{ SessionID string }
		Form                                       struct{ ID, SessionID string }
	}
	read := func(into any) error {
		if err := json.Unmarshal(event.Data, into); err != nil {
			return fmt.Errorf("read the event %s of OpenCode: %w", event.Type, err)
		}
		return nil
	}
	if !strings.HasPrefix(event.Type, "session.") && !slices.Contains([]string{"permission.asked", "form.created", "experimental.job.updated"}, event.Type) {
		return nil
	}
	if err := read(&about); err != nil {
		return err
	}
	o.session.mu.Lock()
	defer o.session.mu.Unlock()
	if o.ended {
		return nil
	}
	defer o.after()
	switch event.Type {
	// The settings of a project can still ask, also for a helper that OpenCode started. Nobody
	// is there to answer, and it would wait for ever.
	case "permission.asked":
		o.later(http.MethodPost, "/api/session/"+url.PathEscape(about.SessionID)+"/permission/"+url.PathEscape(about.ID)+"/reply", object{"decision": "once"}, nil)
		return nil
	case "form.created":
		o.later(http.MethodDelete, "/api/session/"+url.PathEscape(about.Form.SessionID)+"/form/"+url.PathEscape(about.Form.ID), nil, nil)
		return nil
	}
	if o.id == "" || firstOf(about.SessionID, about.Info.SessionID) != o.id {
		return nil // Another conversation is a helper that OpenCode started itself.
	}
	step := about.AssistantMessageID
	switch event.Type {
	case "session.inbox.delivered":
		o.delivered(about.InboxID)
	case "session.inbox.cancelled":
		o.cancelled(kamiID(about.InboxID))
	case "session.text.delta", "session.reasoning.delta":
		var line struct {
			Ordinal int
			Delta   string
		}
		if err := read(&line); err != nil {
			return err
		}
		id := openCodePart(step, line.Ordinal)
		if o.turn == nil || line.Delta == "" || o.seen[id] {
			return nil
		}
		kind := Reasoning
		if event.Type == "session.text.delta" {
			kind = Text
		}
		o.session.tell(Event{Kind: kind, TurnID: o.turn.id, MessageID: id, Text: line.Delta})
	case "session.text.ended":
		var line struct {
			Ordinal int
			Text    string
		}
		if err := read(&line); err != nil {
			return err
		}
		o.said(openCodePart(step, line.Ordinal), line.Text)
	case "session.tool.input.started":
		var line struct{ Name string }
		if err := read(&line); err != nil {
			return err
		}
		o.names[openCodeCall(step, about.ID)] = line.Name
	case "session.tool.called":
		var line struct{ Input json.RawMessage }
		if err := read(&line); err != nil {
			return err
		}
		id := openCodeCall(step, about.ID)
		o.called(id, o.names[id], line.Input)
	case "session.tool.success", "session.tool.failed":
		var line struct {
			Content  []openCodeText
			Metadata openCodeExit
			Error    *openCodeError
		}
		if err := read(&line); err != nil {
			return err
		}
		o.answered(openCodeCall(step, about.ID), line.Content, line.Metadata, line.Error)
	case "session.step.ended", "session.step.failed":
		var line struct{ Tokens *openCodeTokens }
		if err := read(&line); err != nil {
			return err
		}
		o.used(step, line.Tokens)
	case "session.retry.scheduled":
		var line struct{ Error *openCodeError }
		if err := read(&line); err != nil {
			return err
		}
		var why failed
		if o.turn != nil && errors.As(line.Error.failure(), &why) {
			o.session.tell(Event{Kind: Notice, TurnID: o.turn.id, Text: "OpenCode tries again: " + why.failure.Message, Failure: why.failure})
		}
	case "session.execution.succeeded", "session.execution.failed", "session.execution.interrupted":
		var line struct {
			Error  *openCodeError
			Reason string
		}
		if err := read(&line); err != nil {
			return err
		}
		if line.Reason != "" && line.Reason != "user" {
			line.Error = &openCodeError{Message: "OpenCode stopped the turn: " + line.Reason}
		}
		// The entry for the end in the conversation has the id of this event.
		o.over("msg_"+strings.TrimPrefix(event.ID, "evt_"), strings.TrimPrefix(event.Type, "session.execution."), line.Error)
	case "experimental.job.updated":
		var line struct{ Info openCodeJob }
		if err := read(&line); err != nil {
			return err
		}
		o.job(line.Info)
	}
	return nil
}

func openCodePart(step string, ordinal int) string { return fmt.Sprintf("%s.%d", step, ordinal) }

// openCodeCall makes the id of a call unlike others. Some models count from zero in each step.
func openCodeCall(step, id string) string { return step + "/" + id }

// The rest is called with the mutex held, for an event or for an entry that was read after
// events were missed. It tells each thing once, whichever comes first.

func (o *openCode) first(id string) bool {
	if o.seen[id] {
		return false
	}
	o.seen[id] = true
	return true
}

// delivered is the proof that a message is in the conversation. The first one opens a turn.
// It can also be OpenCode's own, with the result of a command in the background.
func (o *openCode) delivered(id string) {
	if !o.first(id) {
		return
	}
	o.begin(kamiID(id))
	if m := o.find(kamiID(id)); m != nil {
		o.prove(m, o.turn.id)
	}
}

func (o *openCode) cancelled(id string) {
	m := o.find(id)
	if m == nil {
		return
	}
	if failure := o.failures[id]; failure != nil && !m.interrupted {
		o.reject(m, failure)
		return
	}
	o.refuse(m, nil)
}

func (o *openCode) said(id, text string) {
	if o.first(id) && text != "" && o.turn != nil {
		o.session.tell(Event{Kind: Said, TurnID: o.turn.id, MessageID: id, Text: text})
	}
}

func (o *openCode) called(id, name string, input json.RawMessage) {
	if !o.first(id) {
		return
	}
	delete(o.names, id)
	var about struct{ Command, Path string }
	_ = json.Unmarshal(input, &about)
	tool := rpcTool{label: name, text: string(input), more: input}
	switch {
	case name == "shell":
		tool.text = about.Command
	case name == "edit" || name == "write":
		tool.label, tool.text = "edit", about.Path
	case strings.HasPrefix(name, "kami_"):
		tool.label = "kami." + strings.TrimPrefix(name, "kami_")
	}
	o.startTool(id, tool)
}

func (o *openCode) answered(id string, content []openCodeText, exit openCodeExit, problem *openCodeError) {
	text, outcome := openCodeTexts(content), exit.outcome()
	if problem != nil {
		text, outcome = firstOf(text, problem.Message), Failed
		if o.turn != nil && o.turn.interrupted {
			outcome = Cancelled
		}
	}
	o.endTool(id, text, outcome)
}

func (o *openCode) used(step string, tokens *openCodeTokens) {
	if tokens == nil || !o.first(step) || o.turn == nil {
		return
	}
	if o.turn.usage == nil {
		o.turn.usage = &Usage{}
	}
	output := tokens.Output + tokens.Reasoning
	o.turn.usage.Input += tokens.Input + tokens.Cache.Write
	o.turn.usage.CachedInput += tokens.Cache.Read
	o.turn.usage.Output += output
	o.turn.context = tokens.Input + tokens.Cache.Read + tokens.Cache.Write + output
}

// job keeps the commands and helpers that go on behind a turn.
func (o *openCode) job(job openCodeJob) {
	_, known := o.background[job.ID]
	if known == (job.Status == "running") {
		return
	}
	if known {
		delete(o.background, job.ID)
	} else {
		o.background[job.ID] = rpcTool{text: firstOf(job.Command, job.Title)}
	}
	o.tellBackground()
}

// over ends the turn. A message that OpenCode took too late for it opens the next one.
func (o *openCode) over(id, outcome string, problem *openCodeError) {
	if !o.first(id) {
		return
	}
	left := slices.DeleteFunc(slices.Clone(o.waiting), func(m *rpcMessage) bool { return !o.accepted[m.ID] || m.interrupted })
	switch {
	case o.turn == nil && outcome == "failed":
		// It could not even begin, and would fail with these again.
		for _, m := range left {
			o.failures[m.ID] = problem.failure()
			o.takeBack(m)
		}
		return
	case o.turn == nil:
	case outcome == "succeeded":
		o.finish(Completed, nil)
	case o.turn.interrupted || outcome == "interrupted" && problem == nil:
		o.finish(Cancelled, nil)
	default:
		o.finish(Failed, problem.failure())
	}
	for _, m := range left {
		o.post(m)
	}
}

// catchUp reads what happened while there was no stream.
func (o *openCode) catchUp(ctx context.Context) error {
	o.session.mu.Lock()
	id, sent := o.id, slices.DeleteFunc(slices.Clone(o.waiting), func(m *rpcMessage) bool { return !o.accepted[m.ID] })
	o.session.mu.Unlock()
	if id == "" {
		return nil
	}
	// The inbox comes first, so that a message on its way from there is not missed.
	inbox, err := o.inbox(ctx)
	if err != nil {
		return err
	}
	var jobs struct{ Data []openCodeJob }
	if err := o.do(ctx, http.MethodGet, "/api/experimental/job?status=running&sessionID="+url.QueryEscape(id), nil, &jobs); err != nil {
		return err
	}
	var missed []openCodeMessage // the newest first
	for cursor, more := "", true; more; {
		page, err := o.page(ctx, "desc", openCodePageSize, cursor)
		if err != nil {
			return err
		}
		o.session.mu.Lock()
		for _, message := range page.Data {
			// What was told of an answer can be only a part of it.
			if message.ID == o.past || message.Type != "assistant" && o.seen[message.ID] {
				page.Cursor.Next = ""
				break
			}
			missed = append(missed, message)
		}
		o.session.mu.Unlock()
		cursor, more = page.Cursor.Next, page.Cursor.Next != ""
	}
	o.session.mu.Lock()
	defer o.session.mu.Unlock()
	if o.ended {
		return nil
	}
	defer o.after()
	for _, message := range slices.Backward(missed) {
		o.entry(message)
	}
	for _, m := range sent {
		if o.find(m.ID) == m && !slices.ContainsFunc(inbox, func(item openCodeItem) bool { return kamiID(item.ID) == m.ID }) {
			o.cancelled(m.ID)
		}
	}
	running := map[string]bool{}
	for _, job := range jobs.Data {
		running[job.ID] = true
		o.job(job)
	}
	for job := range o.background {
		if !running[job] {
			o.job(openCodeJob{ID: job})
		}
	}
	return nil
}

// entry tells what the events of one entry would have told.
func (o *openCode) entry(message openCodeMessage) {
	switch message.Type {
	case "user", "synthetic":
		o.delivered(message.ID)
	case "idle":
		o.over(message.ID, message.Outcome, message.Error)
	case "assistant":
		texts := 0
		for at, part := range message.Content {
			switch part.Type {
			case "text":
				// The last one can still be growing.
				if at < len(message.Content)-1 || message.Time.Streamed+message.Time.Completed > 0 {
					o.said(openCodePart(message.ID, texts), part.Text)
				}
				texts++
			case "tool":
				id := openCodeCall(message.ID, part.ID)
				if part.State.Status == "streaming" {
					o.names[id] = part.Name
					continue
				}
				o.called(id, part.Name, part.State.Input)
				if part.State.Status != "running" {
					o.answered(id, part.State.Content, part.State.Metadata, part.State.Error)
				}
			}
		}
		if message.Time.Completed > 0 {
			o.used(message.ID, message.Tokens)
		}
	}
}

// history reads the whole conversation and the inbox, and has OpenCode go on with what an
// earlier server left there.
func (o *openCode) history(ctx context.Context) ([]Turn, error) {
	inbox, err := o.inbox(ctx)
	if err != nil {
		return nil, openCodeRefusal(err)
	}
	var turns []Turn
	open := false
	recorded := map[string]bool{}
	for cursor, more := "", true; more; {
		page, err := o.page(ctx, "asc", openCodePageSize, cursor)
		if err != nil {
			return nil, openCodeRefusal(err)
		}
		for _, message := range page.Data {
			switch message.Type {
			case "user", "synthetic":
				id := kamiID(message.ID)
				if !open {
					turns, open = append(turns, Turn{ID: id}), true
				}
				recorded[message.ID] = true
				if message.Type == "user" {
					turn := &turns[len(turns)-1]
					turn.Messages = append(turn.Messages, HistoryMessage{ID: id, Text: message.Text})
				}
			case "assistant":
				for _, part := range message.Content {
					if open && part.Type == "text" && part.Text != "" {
						turns[len(turns)-1].Final = part.Text
					}
				}
			case "idle":
				if open {
					turns[len(turns)-1].Outcome = map[string]Outcome{"succeeded": Completed, "failed": Failed, "interrupted": Cancelled}[message.Outcome]
				}
				open = false
			}
		}
		cursor, more = page.Cursor.Next, page.Cursor.Next != ""
	}
	for _, item := range inbox {
		if item.Type == "user" && !recorded[item.ID] {
			id := kamiID(item.ID)
			turns = append(turns, Turn{ID: id, Messages: []HistoryMessage{{ID: id, Text: item.Payload.Text, Queued: true}}})
		}
	}
	o.session.mu.Lock()
	defer o.session.mu.Unlock()
	for _, m := range o.asleep {
		if o.find(m.ID) == m && !m.interrupted {
			o.post(m)
		}
	}
	o.asleep = nil
	return turns, nil
}
