package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"kami/harness/agent"
	"kami/harness/permission"
	"kami/harness/session"
	"kami/internal/hostruntime"
	"kami/plugin"
)

// Host events multiplex personal chat projections. Recovery uses cached
// Session cursors, rather than introducing another journal, network connection
// or global sequence.
type hostStreamEvent struct {
	SessionID string `json:"sessionId,omitempty"`
	Type      string `json:"type"`
	Data      any    `json:"data"`
}

func streamHostEvents(w http.ResponseWriter, r *http.Request, host *hostruntime.NativeHost, filters ...func(string) bool) {
	visible := func(string) bool { return true }
	if len(filters) > 0 && filters[0] != nil {
		visible = filters[0]
	}
	cursors := map[string]*uint64{}
	if raw := r.URL.Query().Get("cursors"); raw != "" {
		if len(raw) > 8192 || json.Unmarshal([]byte(raw), &cursors) != nil || len(cursors) > 20 {
			http.Error(w, "invalid Session cursors", http.StatusBadRequest)
			return
		}
		for id := range cursors {
			if uuid.Validate(id) != nil {
				http.Error(w, "invalid Session cursor ID", http.StatusBadRequest)
				return
			}
		}
	}
	if _, closed := host.StreamSessions(); closed {
		http.Error(w, "Host closed", http.StatusServiceUnavailable)
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		http.Error(w, "stream unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer host.AttachHostStream()()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	send := func(event hostStreamEvent) error {
		if event.SessionID != "" && !visible(event.SessionID) {
			return nil
		}
		data, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if _, err = fmt.Fprintf(w, "event: host\ndata: %s\n\n", data); err != nil {
			return err
		}
		return controller.Flush()
	}
	hostEvents, unsubscribeHost := host.SubscribeHostEvents()
	defer unsubscribeHost()
	var pluginEvents <-chan plugin.StreamEvent
	if host.PluginStreams != nil {
		var unsubscribe func()
		pluginEvents, unsubscribe = host.PluginStreams.Subscribe()
		defer unsubscribe()
	}
	if send(hostStreamEvent{Type: "sessions.changed", Data: struct{}{}}) != nil {
		return
	}
	events := make(chan hostStreamEvent, 64)
	failures := make(chan error, 1)
	// Producers only write to a bounded local channel. One goroutine owns the
	// HTTP writer; cancellation releases producers even when a client is slow.
	emit := func(event hostStreamEvent) error {
		select {
		case events <- event:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	type subscription struct {
		runtime *hostruntime.NativeRuntime
		stop    context.CancelFunc
	}
	watching := map[string]subscription{}
	defer func() {
		for _, sub := range watching {
			sub.stop()
		}
	}()
	discover := func() (bool, bool) {
		live, closed := host.StreamSessions()
		for id := range live {
			if !visible(id) {
				delete(live, id)
			}
		}
		changed := false
		for id, runtime := range live {
			if previous, ok := watching[id]; ok {
				if previous.runtime == runtime {
					continue
				}
				previous.stop()
			}
			changed = true
			childCtx, stop := context.WithCancel(ctx)
			watching[id] = subscription{runtime, stop}
			after, replay := cursors[id]
			go func(id string, worker *hostruntime.NativeRuntime, after *uint64, replay bool) {
				err := followHostSession(childCtx, worker, after, replay, func(kind string, data any) error {
					return emit(hostStreamEvent{SessionID: id, Type: kind, Data: data})
				})
				if err != nil && childCtx.Err() == nil {
					select {
					case failures <- err:
					default:
					}
				}
			}(id, runtime, after, replay)
		}
		for id, sub := range watching {
			if _, ok := live[id]; !ok {
				sub.stop()
				delete(watching, id)
				changed = true
			}
		}
		return changed, closed
	}
	sessionsChanged := host.SessionsChanged()
	if _, closed := discover(); closed {
		return
	}
	// Drafts are in no journal, so a cursor cannot tell what changed while the client
	// was away. Later changes arrive as Host events, which are already subscribed.
	for id := range cursors {
		if host.Drafts == nil || !visible(id) {
			continue
		}
		drafts, err := host.WaitingDrafts(id)
		if err != nil || send(hostStreamEvent{SessionID: id, Type: "drafts.state", Data: map[string]any{"drafts": drafts}}) != nil {
			return
		}
	}
	// A cached cold Session may have acquired a final result while disconnected.
	// Read only the requested cached journals; do not activate or load all history.
	for id, after := range cursors {
		if !visible(id) {
			continue
		}
		if _, ok := watching[id]; ok {
			continue
		}

		if host.ReadHistory != nil {
			opening, err := host.SessionHistoryWindow(ctx, id, sessionformat.HistoryRequest{Kind: sessionformat.HistoryState})
			if err != nil || host.CheckScheduleTarget(ctx, id) != nil {
				if send(hostStreamEvent{SessionID: id, Type: "session.unavailable", Data: struct{}{}}) != nil {
					return
				}
				continue
			}
			if err := replayHistoryWindow(ctx, host, id, opening, after, func(event sessionformat.Event) error {
				if projected, ok := publicChatEvent(event); ok {
					return send(hostStreamEvent{SessionID: id, Type: "session", Data: projected})
				}
				return nil
			}); err != nil {
				return
			}
			questions, err := historyQuestions(opening, true)
			if err != nil {
				return
			}
			var through *uint64
			if opening.Count > 0 {
				seq := opening.Count - 1
				through = &seq
			}
			marks, err := historyMarks(opening)
			if err != nil {
				return
			}
			if changed := marksBetween(marks, after, through); len(changed) > 0 &&
				send(hostStreamEvent{SessionID: id, Type: "chat.marks", Data: marksState(changed, through)}) != nil {
				return
			}
			for _, event := range []hostStreamEvent{
				{SessionID: id, Type: "questions.state", Data: map[string]any{"questions": questions, "throughSeq": through}},
				{SessionID: id, Type: "session.state", Data: map[string]any{"activeTurn": nil, "throughSeq": through}},
				{SessionID: id, Type: "permissions.state", Data: historyPermission(opening)},
				{SessionID: id, Type: "queue.state", Data: map[string]any{"queue": chatQueue(opening.Inbox), "throughSeq": through}},
			} {
				if send(event) != nil {
					return
				}
			}
			continue
		}
		if host.ReadSession == nil {
			continue
		}
		artifact, err := host.SessionArtifact(ctx, id)
		if err != nil || host.CheckScheduleTarget(ctx, id) != nil {
			if send(hostStreamEvent{SessionID: id, Type: "session.unavailable", Data: struct{}{}}) != nil {
				return
			}
			continue
		}
		for _, event := range artifact.Events {
			if after != nil && event.Seq <= *after {
				continue
			}
			if projected, ok := publicChatEvent(event); ok {
				if send(hostStreamEvent{SessionID: id, Type: "session", Data: projected}) != nil {
					return
				}
			}
		}
		marks, err := sessionformat.FoldChatMarks(artifact.Events)
		if err != nil {
			return
		}
		var through *uint64
		if len(artifact.Events) > 0 {
			through = &artifact.Events[len(artifact.Events)-1].Seq
		}
		if changed := marksBetween(marks, after, through); len(changed) > 0 &&
			send(hostStreamEvent{SessionID: id, Type: "chat.marks", Data: marksState(changed, through)}) != nil {
			return
		}
		if send(hostStreamEvent{SessionID: id, Type: "questions.state", Data: map[string]any{"questions": coldChatQuestions(artifact.Events)}}) != nil {
			return
		}
		inbox, err := sessionformat.FoldInbox(artifact.Events)
		if err != nil {
			return
		}
		state := permission.Read(artifact.Events)
		for _, event := range []hostStreamEvent{
			{SessionID: id, Type: "session.state", Data: map[string]any{"activeTurn": nil}},
			{SessionID: id, Type: "permissions.state", Data: state},
			{SessionID: id, Type: "queue.state", Data: map[string]any{"queue": chatQueue(inbox)}},
		} {
			if send(event) != nil {
				return
			}
		}
	}
	var scheduleChanged, scheduleDone <-chan struct{}
	var pluginsChanged, pluginsDone <-chan struct{}
	if host.PluginsChanges != nil {
		pluginsChanged, pluginsDone = host.PluginsChanges()
		if send(hostStreamEvent{Type: "extensions.changed", Data: struct{}{}}) != nil {
			return
		}
	}
	var mcpChanged, mcpDone <-chan struct{}
	if host.MCPChanges != nil {
		mcpChanged, mcpDone = host.MCPChanges()
		if host.PluginsChanges == nil && send(hostStreamEvent{Type: "extensions.changed", Data: struct{}{}}) != nil {
			return
		}
	}
	if host.Schedule != nil {
		scheduleChanged, scheduleDone = host.Schedule.Changes()
	}
	if send(hostStreamEvent{Type: "schedule/changed", Data: struct{}{}}) != nil {
		return
	}
	refresh := func() bool {
		sessionsChanged = host.SessionsChanged()
		changed, closed := discover()
		return !closed && (!changed || send(hostStreamEvent{Type: "sessions.changed", Data: struct{}{}}) == nil)
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-pluginsDone:
			return
		case <-mcpDone:
			return
		case <-mcpChanged:
			mcpChanged, mcpDone = host.MCPChanges()
			if send(hostStreamEvent{Type: "extensions.changed", Data: struct{}{}}) != nil {
				return
			}
		case <-pluginsChanged:
			pluginsChanged, pluginsDone = host.PluginsChanges()
			if send(hostStreamEvent{Type: "extensions.changed", Data: struct{}{}}) != nil {
				return
			}
		case <-failures:
			return // Reconnect resumes from client-owned cursors.
		case <-scheduleDone:
			return
		case <-scheduleChanged:
			scheduleChanged, scheduleDone = host.Schedule.Changes()
			if send(hostStreamEvent{Type: "schedule/changed", Data: struct{}{}}) != nil {
				return
			}
		case event, ok := <-hostEvents:
			if !ok {
				return // It missed an event. The client reads its state again on reconnect.
			}
			if send(hostStreamEvent{SessionID: event.SessionID, Type: event.Type, Data: event.Data}) != nil {
				return
			}
		case event := <-pluginEvents:
			if send(hostStreamEvent{Type: "plugin.event", Data: event}) != nil {
				return
			}
		case event := <-events:
			if send(event) != nil {
				return
			}
		case <-sessionsChanged:
			if !refresh() {
				return
			}
		case <-tick.C:
			if !refresh() {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil || controller.Flush() != nil {
				return
			}
		}
	}
}

func followHostSession(ctx context.Context, worker NativeWorkerHTTPRuntime, after *uint64, replay bool, send func(string, any) error) error {
	baseline, frames, unsubscribe, err := worker.SubscribeAssistantStreamSnapshot()
	if err != nil {
		return err
	}
	defer unsubscribe()
	reply := liveReply{worker: worker}
	baseline = reply.baseline(baseline)

	var inbox sessionformat.InboxState
	var activeTurn *uint64
	// Marks changed after this event are new to the client.
	marksAfter := after
	sinceStart := func(first uint64) {
		marksAfter = nil
		if first > 0 {
			before := first - 1
			marksAfter = &before
		}
	}
	if reader, ok := worker.(historyWindowRuntime); ok {
		request := sessionformat.HistoryRequest{Kind: sessionformat.HistoryState}
		if !replay {
			request.Kind = sessionformat.HistoryTurns
			request.Limit = 20
		}
		opening, readErr := reader.HistoryWindow(ctx, request)
		if readErr != nil {
			return readErr
		}
		if after != nil && (*after >= opening.Count) {
			return errors.New("Session cursor is ahead of journal")
		}
		inbox = opening.Inbox
		if opening.Boundary.Open {
			turn := opening.Boundary.Turn
			activeTurn = &turn
		}
		if err := send("assistant-stream-baseline", map[string]any{"baseline": baseline}); err != nil {
			return err
		}
		if replay {
			cursor := after
			for opening.Count > 0 && (cursor == nil || *cursor < opening.Count-1) {
				page, err := worker.DurableEventsAfter(cursor, 200)
				if err != nil {
					return err
				}
				if len(page) == 0 || page[0].Seq >= opening.Count {
					return errors.New("Session history ended before opening cut")
				}
				for _, event := range page {
					if event.Seq >= opening.Count {
						break
					}
					if projected, ok := publicChatEvent(event); ok {
						if err := send("session", projected); err != nil {
							return err
						}
					}
					seq := event.Seq
					cursor = &seq
				}
			}
		} else {
			if len(opening.Events) > 0 {
				sinceStart(opening.Events[0].Seq)
			}
			for _, event := range opening.Events {
				if projected, ok := publicChatEvent(event); ok {
					if err := send("session", projected); err != nil {
						return err
					}
				}
			}
		}
		after = nil
		if opening.Count > 0 {
			seq := opening.Count - 1
			after = &seq
		}
	} else {
		events, err := worker.DurableSessionEvents()
		if err != nil {
			return err
		}
		inbox, err = sessionformat.FoldInbox(events)
		if err != nil {
			return err
		}
		if after != nil && (len(events) == 0 || *after >= uint64(len(events))) {
			return errors.New("Session cursor is ahead of journal")
		}
		// A Session can produce events between its creation/history response and
		// discovery by this Host stream. With no supplied cursor, overlap the same
		// bounded recent history page as the client; sequence deduplication makes
		// this safe. Never silently skip the first message or tool call.
		var recentStart uint64
		if !replay && len(events) > 0 {
			page, err := makeChatTranscript(events, nil, 20)
			if err != nil {
				return err
			}
			if len(page.Events) > 0 {
				recentStart = page.Events[0].Seq
			}
			sinceStart(recentStart)
		}
		if err := send("assistant-stream-baseline", map[string]any{"baseline": baseline}); err != nil {
			return err
		}
		for _, event := range events {
			if event.Type == "turn/start" {
				var row struct {
					Turn uint64 `json:"turn"`
				}
				_ = json.Unmarshal(event.Data, &row)
				activeTurn = &row.Turn
			} else if event.Type == "turn/end" {
				activeTurn = nil
			}
			if replay && (after == nil || event.Seq > *after) || !replay && event.Seq >= recentStart {
				if projected, ok := publicChatEvent(event); ok {
					if err := send("session", projected); err != nil {
						return err
					}
				}
			}
		}
		if len(events) > 0 {
			seq := events[len(events)-1].Seq
			after = &seq
		}
	}

	if err := send("session.state", map[string]any{"activeTurn": activeTurn, "throughSeq": after}); err != nil {
		return err
	}
	sendMarks := func(marks map[string]chatMark) error {
		if len(marks) == 0 {
			return nil
		}
		return send("chat.marks", marksState(marks, after))
	}
	marks, err := worker.ChatMarks()
	if err != nil {
		return err
	}
	if err := sendMarks(marksBetween(marks, marksAfter, after)); err != nil {
		return err
	}
	if placed, err := reply.place(); err != nil {
		return err
	} else if err := sendMarks(placed); err != nil {
		return err
	}
	if err := send("queue.state", map[string]any{"queue": chatQueue(inbox), "throughSeq": after}); err != nil {
		return err
	}
	var previousQuestions string
	var previousPermission permission.State
	syncQuestions := func() error {
		if runtime, ok := worker.(permissionRuntime); ok {
			state, err := runtime.GetPermission()
			if err != nil {
				return err
			}
			if state != previousPermission {
				if err := send("permissions.state", map[string]any{"mode": state.Mode, "approval": state.Approval, "throughSeq": after}); err != nil {
					return err
				}
				previousPermission = state
			}
		}
		questions, err := worker.PendingQuestions()
		if err != nil {
			return err
		}
		data := map[string]any{"questions": questions, "throughSeq": after}
		encoded, err := json.Marshal(data)
		if err != nil {
			return err
		}
		if string(encoded) != previousQuestions {
			if err := send("questions.state", data); err != nil {
				return err
			}
			previousQuestions = string(encoded)
		}
		return nil
	}
	if err := syncQuestions(); err != nil {
		return err
	}
	if err := send("session.cursor", map[string]any{"cursor": after}); err != nil {
		return err
	}
	openAttempts := map[string]int{}
	if active := baseline.ActiveAttempt; active != nil {
		openAttempts[active.AttemptID] = active.NextIndex
	}
	poll := func() error {
		moved, queueDirty := false, false
		for {
			pageStart := after
			page, err := worker.DurableEventsAfter(after, 200)
			if err != nil {
				return err
			}
			for _, event := range page {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				seq := event.Seq
				after = &seq
				moved = true
				if event.Type == "agent/inbox/spliced" {
					inbox, err = inbox.Next(event)
					if err != nil {
						return err
					}
					queueDirty = true
				}
				if projected, ok := publicChatEvent(event); ok {
					if err := send("session", projected); err != nil {
						return err
					}
				}
			}
			changed, err := followedMarks(worker, page, pageStart, after)
			if err != nil {
				return err
			}
			if err := sendMarks(changed); err != nil {
				return err
			}
			if len(page) < 200 {
				break
			}
		}
		if queueDirty {
			if err := send("queue.state", map[string]any{"queue": chatQueue(inbox), "throughSeq": after}); err != nil {
				return err
			}
		}
		if err := syncQuestions(); err != nil {
			return err
		}
		if moved {
			return send("session.cursor", map[string]any{"cursor": after})
		}
		return nil
	}
	forward := func(frame agent.NativeAssistantStreamFrame) error {
		switch frame.Type {
		case "start":
			openAttempts[frame.AttemptID] = 0
		case "chunk", "end":
			next, seen := openAttempts[frame.AttemptID]
			if !seen || frame.Index == nil || *frame.Index != next {
				delete(openAttempts, frame.AttemptID)
				return nil
			}
			if frame.Type == "end" {
				delete(openAttempts, frame.AttemptID)
			} else {
				openAttempts[frame.AttemptID] = next + 1
			}
		default:
			return nil
		}
		if projected, ok := publicNativeAssistantFrame(frame); ok {
			projected.Chunk = chatAssistantChunk(projected.Chunk)
			projected, marks, err := reply.forward(projected)
			if err != nil {
				return err
			}
			if err := sendMarks(marks); err != nil {
				return err
			}
			return send("assistant-stream", map[string]any{"frame": projected})
		}
		return nil
	}
	overflow := func() error {
		select {
		case <-worker.Done():
			return poll()
		default:
		}
		return errors.New("assistant stream overflow: reconnect from snapshot")
	}
	// Saved events and questions wake the stream. The timer covers state that
	// has no signal of its own.
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		// Take the signals before reading, so nothing slips in between.
		eventsChanged, questionsChanged := worker.StreamChanges()
		// A reply is saved after its last chunk was published. Send those chunks
		// first, so the client never sees one after the saved reply.
		for range len(frames) {
			frame, ok := <-frames
			if !ok {
				return overflow()
			}
			if err := forward(frame); err != nil {
				return err
			}
		}
		if err := poll(); err != nil {
			return err
		}
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-worker.Done():
				return poll()
			case <-eventsChanged:
				waiting = false
			case <-questionsChanged:
				waiting = false
			case <-tick.C:
				waiting = false
			case frame, ok := <-frames:
				if !ok {
					return overflow()
				}
				if err := forward(frame); err != nil {
					return err
				}
			}
		}
	}
}
