package proactive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/harness/failure"
	"kami/internal/durablefs"
	"kami/internal/localstate"
)

type Storage interface {
	Load() (State, error)
	Save(State) error
}

type FileStorage struct{ Path string }

func (f FileStorage) Load() (State, error) {
	data, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return State{}, nil
	}
	if err != nil {
		return State{}, err
	}
	var state State
	err = json.Unmarshal(data, &state)
	return state, err
}

func (f FileStorage) Save(state State) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := durablefs.EnsureDirectory(filepath.Dir(f.Path)); err != nil {
		return err
	}
	return localstate.WritePrivate(f.Path, data)
}

// Completed records a normally completed durable turn. LegacyResult is populated only
// when recovering legacy structured-output history.
type Completed struct {
	Turn         uint64
	CompletedAt  int64
	Upkeep       bool // the turn was the one that puts the notes in order
	LegacyResult LegacyResult
}

// Hooks bind Host assembly and durable message admission to the scheduler.
// There is deliberately no step executor, tool dispatcher or child manager.
type Hooks struct {
	Prepare                   func(context.Context, State) error
	Collect                   func(context.Context, State) error
	Execute                   func(context.Context, State, WakeReason) (Completed, error)
	Recover                   func(context.Context, State) (*Completed, error)
	ReadLegacyResult          func(context.Context, State, uint64) (Completed, error)
	DeliverLegacyNotification func(context.Context, State, Completed, string) error
	AcceptPlugin              func(context.Context, State, PluginEvent) error
	// EventTaken runs on the driver after durable inbox admission, never in Notify.
	EventTaken func(PluginEvent) error
	Disabled   func() error
	// PrepareMessage finds where a message goes. It gives news that the Agent has to look at
	// first, if there is any.
	PrepareMessage func(context.Context, *OwnerMessage) (news string, err error)
	// Deliver takes a message one step further. Repeating a step changes nothing.
	Deliver func(context.Context, State, OwnerMessage) (OwnerMessage, Delivery, error)
	// AcceptNews puts news of a task in the Agent's inbox, once per message ID.
	AcceptNews func(context.Context, State, Message) error
	// Upkeep tells once a day whether notes have changed, so that a run puts them in
	// order. Without a change there is no run.
	Upkeep func(context.Context) (bool, error)
	// Zone is the owner's, for the hour of the upkeep. Without it the Host's holds.
	Zone *time.Location
}

type Service struct {
	mu            sync.Mutex
	state         State
	storage       Storage
	hooks         Hooks
	now           func() time.Time
	wake          chan func() // carries the release of a clock.Hold
	messages      chan func() // the same for the messages to the owner
	enabled       bool
	configured    bool
	enablePending bool // a user off→on transition, not initial Host synchronization
	requested     bool // the user asked for a run now
	running       bool
	driving       bool
	timer         *clock.Timer // the driver's; it alone uses timer and release
	release       func()
	cancel        context.CancelFunc
	changeVersion uint64        // process-local collection boundary, not an event queue
	pendingEvents []PluginEvent // bounded runtime-only handoff to the ordinary inbox
}

func NewService(storage Storage, hooks Hooks) (*Service, error) {
	if storage == nil || hooks.Prepare == nil || hooks.Collect == nil || hooks.Execute == nil {
		return nil, errors.New("incomplete proactive Host integration")
	}
	state, err := storage.Load()
	if err != nil {
		return nil, err
	}
	if state.SessionID == "" {
		state.SessionID = uuid.NewString()
		if err := storage.Save(state); err != nil {
			return nil, err
		}
	}
	if uuid.Validate(state.SessionID) != nil || (state.MainSessionID != "" && uuid.Validate(state.MainSessionID) != nil) {
		return nil, errors.New("invalid proactive Session identity")
	}
	if state.SchemaVersion == 0 {
		if state.NextCheck != nil {
			state.Progress = append(state.Progress, Progress{ID: "legacy-next-check", At: state.NextCheck.At, Purpose: state.NextCheck.Reason})
			state.NextCheck = nil
		}
		state.SchemaVersion = 1
		if err := storage.Save(state); err != nil {
			return nil, err
		}
	}
	if hooks.Zone == nil {
		hooks.Zone = time.Local
	}
	if hooks.Upkeep != nil && state.UpkeepAt == 0 {
		state.UpkeepAt = clock.Now().UnixMilli()
		if err := storage.Save(state); err != nil {
			return nil, err
		}
	}
	return &Service{state: state, storage: storage, hooks: hooks, now: clock.Now, wake: make(chan func(), 1), messages: make(chan func(), 1)}, nil
}

func (s *Service) signal() {
	release := clock.Hold()
	select {
	case s.wake <- release:
	default:
		release()
	}
}

// Configure receives committed Host account settings; they are not inferred
// from whether a chat SSE client happens to be connected.
func (s *Service) Configure(enabled bool, main string) error {
	if err := s.configure(enabled, main); err != nil {
		return err
	}
	// Connector reporting takes its own lock before Notify takes mu. Clear
	// outside mu so disabling cannot deadlock with a report being offered.
	if !enabled && s.hooks.Disabled != nil {
		return s.hooks.Disabled()
	}
	return nil
}

func (s *Service) configure(enabled bool, main string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	configured := s.configured
	if s.enabled == enabled && (main == "" || main == s.state.MainSessionID) {
		s.configured = true
		return nil // Reapplying the same settings is not a new trigger.
	}
	if main != "" {
		if uuid.Validate(main) != nil || (s.state.MainSessionID != "" && main != s.state.MainSessionID) {
			return errors.New("invalid proactive main Session target")
		}
		s.state.MainSessionID = main
	}
	s.configured = true
	if enabled && !s.enabled {
		s.state.LastError = ""
		s.enablePending = configured
		for i := range s.state.Messages {
			s.state.Messages[i].RetryAt = 0
		}
	}
	s.enabled = enabled
	if !enabled {
		s.enablePending, s.requested = false, false
		s.pendingEvents = nil
	}
	if !enabled && s.cancel != nil {
		s.cancel()
	}
	err := s.save(s.state)
	s.signal()
	if enabled {
		s.Delivered()
	}
	return err
}

// Changed stores only a wake opportunity and its time. Actual contents are
// collected later from their authoritative sources.
func (s *Service) Changed() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changeVersion++
	s.state.Changed(s.now())
	if s.state.DeliveryMessageID != "" {
		s.state.LastError = ""
	}
	err := s.save(s.state)
	s.signal()
	return err
}

// Notify offers a run immediately, independently of conversation quiet/minimum
// intervals. It never enters a live Agent or interrupts an executing turn.
func (s *Service) Notify(event PluginEvent) (EventReceipt, error) {
	if err := event.EventInput.Validate(); err != nil {
		return EventReceipt{}, err
	}
	switch event.Source.Kind {
	case "plugin":
		if event.Source.PluginID == "" || event.Source.InstanceID == "" || event.Source.ConnectionID != "" {
			return EventReceipt{}, errors.New("plugin event requires a Host-owned source")
		}
	case "connector":
		if event.Source.ConnectionID == "" || event.Source.PluginID != "" || event.Source.InstanceID != "" {
			return EventReceipt{}, errors.New("connector event requires a Host-owned source")
		}
	default:
		return EventReceipt{}, errors.New("event requires a Host-owned source")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled {
		return EventReceipt{Reason: "disabled"}, nil
	}
	if s.state.MainSessionID == "" || s.hooks.AcceptPlugin == nil {
		return EventReceipt{Reason: "not-ready"}, nil
	}
	if len(s.pendingEvents) >= 64 {
		return EventReceipt{Reason: "queue-full"}, nil
	}
	event.Data = append(json.RawMessage(nil), event.Data...)
	event.ReceivedAt = s.now().UTC().Format(time.RFC3339Nano)
	event.MessageID = uuid.NewString()
	s.pendingEvents = append(s.pendingEvents, event)
	s.state.LastError = ""
	s.signal()
	return EventReceipt{Accepted: true, MessageID: event.MessageID}, nil
}

// TaskNews saves what a task of this Agent asks or reports, and wakes the Agent. The
// news is safe when it returns nil. While proactive work is off, it waits.
func (s *Service) TaskNews(news Message) error {
	if s.hooks.AcceptNews == nil {
		return errors.New("background work cannot take news of tasks")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.state.News, func(m Message) bool { return m.ID == news.ID }) {
		return nil
	}
	next := s.snapshotLocked()
	next.News, next.LastError = append(next.News, news), ""
	if err := s.saveLocked(next); err != nil {
		return err
	}
	s.signal()
	return nil
}

// RunNow starts a run at the user's request. A run that is already going counts
// as the requested one. It reports false while proactive work is off.
func (s *Service) RunNow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled || s.state.MainSessionID == "" {
		return false
	}
	if !s.running {
		s.requested, s.state.LastError = true, ""
		s.signal()
	}
	return true
}

// ModelChanged allows a previously unavailable or invalid model to resume.
// It is not a public 'run now' trigger and does not invent a business timer.
func (s *Service) ModelChanged() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.LastError = ""
	for i := range s.state.Messages {
		s.state.Messages[i].RetryAt = 0
	}
	err := s.save(s.state)
	s.signal()
	s.Delivered()
	return err
}

func (s *Service) snapshotLocked() State {
	state := s.state
	state.Progress = slices.Clone(state.Progress)
	state.ActiveProgress = slices.Clone(state.ActiveProgress)
	state.News = slices.Clone(state.News)
	state.Messages = slices.Clone(state.Messages)
	state.Sent = slices.Clone(state.Sent)
	if state.NextCheck != nil {
		value := *state.NextCheck
		state.NextCheck = &value
	}
	return state
}

func (s *Service) Snapshot() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := Status{Enabled: s.enabled, Phase: "waiting", LastRunStartedAt: s.state.LastRunStartedAt, LastCompletedAt: s.state.LastCompletedAt, Error: s.state.LastError}
	for _, item := range s.state.Progress {
		if status.NextRunAt == 0 || item.UnixMilli() < status.NextRunAt {
			status.NextRunAt, status.NextRunPurpose = item.UnixMilli(), item.Purpose
		}
	}
	status.NextCheckAt, status.NextCheckReason = status.NextRunAt, status.NextRunPurpose // Older clients.
	status.ProgressCount = len(s.state.Progress)

	switch {
	case !s.enabled:
		status.Phase = "disabled"
	case s.running:
		status.Phase = "running"
	case s.state.LastError == "model_not_configured" || s.state.LastError == "model_selection_unavailable":
		status.Phase = "waiting-for-model"
	case s.state.LastError != "":
		status.Phase = "error"
	case s.state.MainSessionID == "":
		status.Phase = "waiting-for-main"
	}
	return status
}

// errStateNotSaved marks a run stopped by storage. Run retries it.
var errStateNotSaved = errors.New("proactive state not saved")

func (s *Service) save(state State) error {
	if err := s.storage.Save(state); err != nil {
		return fmt.Errorf("%w: %w", errStateNotSaved, err)
	}
	return nil
}

func (s *Service) fail(ctx context.Context, err error) error {
	failure.Report(ctx, err, "background work")
	s.mu.Lock()
	defer s.mu.Unlock()
	// Runner errors must already be safe for the user's settings page. Do not
	// pass an HTTP response, secret-bearing command line or prompt as an error.
	s.state.LastError = err.Error()
	if errors.Is(err, errStateNotSaved) {
		// Storage may work again by now. Saving this as an ordinary failure
		// would stop the driver instead of retrying.
		return err
	}
	return s.save(s.state)
}

func (s *Service) apply(completed Completed) error {
	if completed.Turn == 0 || completed.CompletedAt == 0 {
		return errors.New("background turn has no committed completion")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if completed.Turn <= s.state.CompletedTurn {
		return nil
	}
	next := s.snapshotLocked()
	// Retire only due arrangements from this run, preserving concurrent additions
	// and arrangements the Agent changed while working.
	for _, active := range next.ActiveProgress {
		if completed.Upkeep {
			break // It did none of them.
		}
		next.Progress = slices.DeleteFunc(next.Progress, func(p Progress) bool { return p == active })
	}
	next.ActiveProgress = nil
	// One-way compatibility for existing structured-output journals.
	if completed.LegacyResult.WorkSummary != "" {
		raw, _ := json.Marshal(completed.LegacyResult)
		if _, err := DecodeLegacyResult(raw, time.Time{}); err != nil {
			return err
		}
		next.Progress = slices.DeleteFunc(next.Progress, func(p Progress) bool { return p.ID == "legacy-next-check" })
		next.Progress = append(next.Progress, Progress{ID: "legacy-next-check", At: completed.LegacyResult.NextCheck.At, Purpose: completed.LegacyResult.NextCheck.Reason})
		if completed.LegacyResult.Notify != nil {
			next.DeliveryTurn = completed.Turn
			next.DeliveryMessageID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("kami/proactive/%s/%d", next.SessionID, completed.Turn))).String()
		}
	}
	next.CompletedTurn, next.LastCompletedAt, next.LastError = completed.Turn, completed.CompletedAt, ""
	next.RunPending = false
	return s.saveLocked(next)
}

func (s *Service) deliverLegacyNotification(ctx context.Context) error {
	s.mu.Lock()
	if !s.enabled {
		s.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	state := s.snapshotLocked()
	s.mu.Unlock()
	defer func() { cancel(); s.mu.Lock(); s.cancel = nil; s.mu.Unlock() }()

	if state.DeliveryMessageID == "" {
		return nil
	}
	completed, err := s.hooks.ReadLegacyResult(ctx, state, state.DeliveryTurn)
	if err != nil {
		return err
	}
	if completed.LegacyResult.Notify == nil {
		return errors.New("pending proactive delivery has no notification")
	}
	if err := s.hooks.DeliverLegacyNotification(ctx, state, completed, state.DeliveryMessageID); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.DeliveryMessageID, s.state.DeliveryTurn = "", 0
	return s.save(s.state)
}

func (s *Service) runOnce(ctx context.Context, reason WakeReason) error {
	ctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	if !s.enabled || s.running || s.state.MainSessionID == "" {
		s.mu.Unlock()
		cancel()
		return nil
	}
	s.running, s.cancel = true, cancel
	s.enablePending, s.requested = false, false
	s.state.LastError = ""
	s.state.RunPending = true
	s.state.ActiveProgress = nil
	lastUpkeep := s.state.UpkeepAt
	if reason == UpkeepWake {
		// Other work is not due in this run, and waits no longer because of it.
		s.state.UpkeepAt = s.now().UnixMilli() // Also if it fails, or it would be tried without a pause.
	} else {
		s.state.LastRunStartedAt = s.now().UnixMilli()
		for _, item := range s.state.Progress {
			if item.UnixMilli() <= s.state.LastRunStartedAt {
				s.state.ActiveProgress = append(s.state.ActiveProgress, item)
			}
		}
	}
	state := s.snapshotLocked()
	var event *PluginEvent
	if len(s.pendingEvents) > 0 && reason != UpkeepWake { // One turn takes one message.
		copy := s.pendingEvents[0]
		event = &copy
	}
	err := s.save(s.state)
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.running, s.cancel = false, nil
		s.mu.Unlock()
	}()
	if err != nil {
		return err
	}
	if err := s.hooks.Prepare(ctx, state); err != nil {
		return err
	}
	s.mu.Lock()
	version := s.changeVersion
	s.mu.Unlock()
	if err := s.hooks.Collect(ctx, state); err != nil {
		return err
	}
	s.mu.Lock()
	if version == s.changeVersion && reason != UpkeepWake {
		s.state.PendingChange = false
	}
	err = s.save(s.state)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if event != nil {
		if err := s.hooks.AcceptPlugin(ctx, state, *event); err != nil {
			return err
		}
		if s.hooks.EventTaken != nil {
			if err := s.hooks.EventTaken(*event); err != nil {
				return err
			}
		}
		s.mu.Lock()
		if len(s.pendingEvents) > 0 && s.pendingEvents[0].MessageID == event.MessageID {
			s.pendingEvents = s.pendingEvents[1:]
		}
		s.mu.Unlock()
	}
	// One turn takes one message, so each run brings one.
	if event == nil && len(state.News) > 0 && reason != UpkeepWake {
		news := state.News[0]
		if err := s.hooks.AcceptNews(ctx, state, news); err != nil {
			return err
		}
		s.mu.Lock()
		next := s.snapshotLocked()
		next.News = slices.DeleteFunc(next.News, func(m Message) bool { return m.ID == news.ID })
		err = s.saveLocked(next)
		s.mu.Unlock()
		if err != nil {
			return err
		}
	}
	completed, err := s.hooks.Execute(ctx, state, reason)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.apply(completed); err != nil {
		return err
	}
	if completed.Upkeep {
		slog.Info("upkeep.completed")
		if state.PendingChange { // A run for the change took the message of an earlier upkeep.
			s.mu.Lock()
			s.state.PendingChange = true
			err := s.save(s.state)
			s.mu.Unlock()
			if err != nil {
				return err
			}
		}
	} else if reason == UpkeepWake {
		// The turn took a message that was waiting since an earlier run.
		s.mu.Lock()
		s.state.UpkeepAt = lastUpkeep
		s.mu.Unlock()
	}
	// The run is over, even if its turn was already recorded and apply skipped it.
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.state.RunPending {
		return nil
	}
	s.state.RunPending = false
	return s.save(s.state)
}

// upkeepDue asks whether there is anything to put in order. If not, it is done for today.
func (s *Service) upkeepDue(ctx context.Context) (bool, error) {
	due, err := s.hooks.Upkeep(ctx)
	if err != nil && ctx.Err() == nil {
		slog.Error("upkeep.failed", "error", err)
		failure.Report(ctx, err, "looking for notes to put in order")
	}
	if due || ctx.Err() != nil {
		return due, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.UpkeepAt = s.now().UnixMilli()
	return false, s.save(s.state)
}

// Run is the single external owner of this background Agent. Multiple trigger
// paths converge here; none can start concurrent turns or steer a live turn.
func (s *Service) Run(ctx context.Context) error {
	s.mu.Lock()
	if s.driving {
		s.mu.Unlock()
		return errors.New("proactive service already has a driver")
	}
	s.driving = true
	s.mu.Unlock()
	if s.hooks.Deliver != nil {
		ctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); s.deliverMessages(ctx) }()
		defer func() { cancel(); <-done }()
	}
	s.timer, s.release = clock.NewTimer(0), clock.Hold()
	defer func() {
		s.timer.Stop()
		s.release()
		select {
		case release := <-s.wake:
			release()
		default:
		}
		s.mu.Lock()
		s.driving = false
		s.mu.Unlock()
	}()
	for {
		err := s.drive(ctx)
		if err == nil || ctx.Err() != nil {
			return nil
		}
		slog.Error("proactive state could not be saved; retrying", "error", err)
		failure.Report(ctx, err, "saving the state of background work")
		timer := time.NewTimer(saveRetry)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		// As after a Host restart, recovery decides what the interrupted run needs.
		s.mu.Lock()
		s.state.LastError = ""
		s.mu.Unlock()
	}
}

const saveRetry = 30 * time.Second

// pause waits for a wake or, unless at is zero, for that time. It reports
// whether the time came. The driver waits for work nowhere else, so simulated
// time stands still until it is back here.
func (s *Service) pause(ctx context.Context, at time.Time) bool {
	if at.IsZero() {
		s.timer.Stop()
	} else {
		s.timer.Reset(at.Sub(s.now()))
	}
	s.release()
	select {
	case <-ctx.Done():
	case s.release = <-s.wake:
	case <-s.timer.C:
		return true
	}
	return false
}

// drive returns an error only when state could not be saved.
func (s *Service) drive(ctx context.Context) error {
	if s.hooks.Recover != nil {
		completed, err := s.hooks.Recover(ctx, s.Snapshot())
		if err != nil {
			if err := s.fail(ctx, err); err != nil {
				return err
			}
		} else if completed != nil {
			if err := s.apply(*completed); err != nil {
				return err
			}
		}
	}
	for ctx.Err() == nil {
		s.mu.Lock()
		state, enabled, enablePending, requested, pendingEvent := s.snapshotLocked(), s.enabled, s.enablePending, s.requested, len(s.pendingEvents) > 0
		s.mu.Unlock()
		if !enabled || state.MainSessionID == "" {
			s.pause(ctx, time.Time{})
			continue
		}
		if state.DeliveryMessageID != "" {
			if state.LastError != "" {
				s.pause(ctx, time.Time{})
				continue
			}
			if err := s.deliverLegacyNotification(ctx); err != nil {
				s.mu.Lock()
				enabled := s.enabled
				s.mu.Unlock()
				if ctx.Err() != nil {
					return nil
				}
				if enabled {
					if err := s.fail(ctx, err); err != nil {
						return err
					}
				}
			}
			continue
		}
		at, reason := state.NextWake()
		if enablePending {
			at, reason = s.now(), EnabledWake
		} else if requested {
			at, reason = s.now(), RequestWake
		} else if state.LastError == "" {
			switch {
			case pendingEvent:
				at, reason = s.now(), PluginWake
			case len(state.News) > 0:
				at, reason = s.now(), TaskWake
			case state.RunPending || state.LastRunStartedAt > state.LastCompletedAt:
				at, reason = s.now(), RecoverWake
			case state.LastCompletedAt == 0:
				at, reason = s.now(), InitialWake
			}
		}
		// What has come up goes first, and an arrangement that was due earlier.
		if next := state.NextUpkeep(s.hooks.Zone); s.hooks.Upkeep != nil && (at.IsZero() || at.After(s.now()) && next.Before(at)) {
			at, reason = next, UpkeepWake
		}
		if at.IsZero() {
			s.pause(ctx, time.Time{})
			continue
		}
		if !s.pause(ctx, at) {
			continue
		}
		if reason == UpkeepWake {
			if due, err := s.upkeepDue(ctx); err != nil {
				return err
			} else if !due {
				continue
			}
		}
		if err := s.runOnce(ctx, reason); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if reason == UpkeepWake {
				slog.Error("upkeep.failed", "error", err)
			}
			s.mu.Lock()
			enabled := s.enabled
			s.mu.Unlock()
			if enabled {
				if err := s.fail(ctx, err); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
