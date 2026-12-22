// Package service manages upper conversations through enginebridge only.
package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/store/files"
)

type BotInput struct {
	Title              string `json:"title"`
	AvatarID           string `json:"avatarId,omitempty"`
	OriginDefinitionID string `json:"originDefinitionId,omitempty"`
	Name               string `json:"name"`
	Identity           string `json:"identity"`
	EngineRef          string `json:"engineRef"`
}
type CreateInput struct {
	Instructions       string     `json:"instructions"`
	OriginDefinitionID string     `json:"originDefinitionId,omitempty"`
	Name               string     `json:"name"`
	Bots               []BotInput `json:"bots"`
}
type Event struct {
	BotID          string                  `json:"botId,omitempty"`
	Status         string                  `json:"status,omitempty"`
	Failure        *enginebridge.Error     `json:"failure,omitempty"`
	Type           string                  `json:"type"`
	TeamID         string                  `json:"teamId,omitempty"`
	TxSeq          domain.Sequence         `json:"txSeq,omitempty"`
	RunID          string                  `json:"runId,omitempty"`
	ConversationID string                  `json:"conversationId,omitempty"`
	Live           *enginebridge.LiveEvent `json:"live,omitempty"`
}
type Service struct {
	store              *files.Store
	bridge             enginebridge.Gateway
	ctx                context.Context
	cancel             context.CancelFunc
	mu                 sync.Mutex
	workers            map[string]chan struct{}
	subs               map[string]map[chan Event]struct{}
	wg                 sync.WaitGroup
	closed             bool
	coordinator        Coordinator
	cliSocket          string
	workspaceRoot      string
	contextLocks       sync.Map
	lifecycleLocks     sync.Map
	workerStops        sync.Map
	cleanupCoordinator func(context.Context, string) error
}

type Coordinator func(context.Context, string, string, *enginebridge.SessionRef, enginebridge.SessionOptions) (enginebridge.Session, error)
type Option func(*Service)

func WithCoordinatorCleanup(cleanup func(context.Context, string) error) Option {
	return func(s *Service) { s.cleanupCoordinator = cleanup }
}

func WithCoordinator(open Coordinator) Option { return func(s *Service) { s.coordinator = open } }
func WithCLISocket(path string) Option        { return func(s *Service) { s.cliSocket = path } }
func WithWorkspaceRoot(path string) Option    { return func(s *Service) { s.workspaceRoot = path } }

func (s *Service) workspace(teamID string) string {
	if s.workspaceRoot == "" {
		return ""
	}
	return filepath.Join(s.workspaceRoot, teamID)
}

func New(ctx context.Context, store *files.Store, bridge enginebridge.Gateway, options ...Option) (*Service, error) {
	if store == nil || bridge == nil {
		return nil, errors.New("Team requires a store and engine gateway")
	}
	runCtx, cancel := context.WithCancel(ctx)
	s := &Service{store: store, bridge: bridge, ctx: runCtx, cancel: cancel, workers: map[string]chan struct{}{}, subs: map[string]map[chan Event]struct{}{}}
	for _, option := range options {
		option(s)
	}
	if s.workspaceRoot != "" && !filepath.IsAbs(s.workspaceRoot) {
		cancel()
		return nil, errors.New("Team workspace root must be absolute")
	}
	teams, err := store.List()
	if err != nil {
		cancel()
		return nil, err
	}
	for _, team := range teams {
		if team.Deleting && !team.Unavailable {
			s.wg.Go(func() { s.resumeDelete(team.ID) })
		}
		if team.Unavailable || team.Deleting {
			continue
		}
		_, err = store.Update(team.ID, func(st *domain.State) error {
			for id, r := range st.Runs {
				if r.Terminal() {
					continue
				}
				if r.Status == "submitting" && r.Ref == nil {
					r.Status = "unknown"
					r.Error = "The previous submission could not be confirmed."
				} else if r.Status == "preparing" {
					r.Status = "queued"
				}
				st.Runs[id] = r
			}
			return nil
		})
		if err != nil {
			cancel()
			return nil, err
		}
		st, _, readErr := store.Read(team.ID)
		if readErr != nil {
			cancel()
			return nil, readErr
		}
		for _, r := range st.Runs {
			if !r.Terminal() {
				s.wake(team.ID, r.ConversationID, r.BotID)
			}
		}
	}
	return s, nil
}
func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, subscribers := range s.subs {
		for ch := range subscribers {
			close(ch)
		}
	}
	s.subs = map[string]map[chan Event]struct{}{}
	return nil
}
func (s *Service) Store() *files.Store                      { return s.store }
func (s *Service) Engines() []enginebridge.EngineDescriptor { return s.bridge.Engines() }
func (s *Service) List() ([]domain.Team, error) {
	teams, err := s.store.List()
	if err != nil {
		return nil, err
	}
	out := make([]domain.Team, 0, len(teams))
	for _, team := range teams {
		if !team.Unavailable {
			out = append(out, team)
		}
	}
	return out, nil
}
func (s *Service) Read(id string) (domain.State, domain.Sequence, error) { return s.store.Read(id) }
func (s *Service) update(id string, fn func(*domain.State) error) error {
	var notices []Event
	commit, err := s.store.Update(id, func(st *domain.State) error {
		if st.Team.Deleting {
			return enginebridge.NewError("team_deleting", "Team deletion is in progress; retry deleting this Team")
		}
		previous := make(map[string]string, len(st.Runs))
		for key, run := range st.Runs {
			previous[key] = executionNoticeKey(run)
		}
		if err := fn(st); err != nil {
			return err
		}
		for key, run := range st.Runs {
			if signature := executionNoticeKey(run); signature != "" && signature != previous[key] {
				failure := run.Failure
				if run.Status == "cancelled" {
					failure = nil
				} else if failure == nil {
					failure = enginebridge.Failure(nil, "execution_failed", run.Error)
				}
				notices = append(notices, Event{Type: "execution.notice", RunID: key, ConversationID: run.ConversationID, BotID: run.BotID, Status: run.Status, Failure: failure})
			}
		}
		return nil
	})
	if err == nil && !commit.At.IsZero() {
		s.publish(id, Event{Type: "changed", TxSeq: commit.Seq})
		for _, event := range notices {
			s.publish(id, event)
		}
	}
	return err
}

// Emit transient notifications on execution changes, never by replaying stored
// executions to a newly connected page.
func executionNoticeKey(run domain.Run) string {
	if run.Status == "cancelled" {
		return "cancelled"
	}
	if run.Status != "failed" && run.Status != "unknown" && run.Status != "blocked" {
		return ""
	}
	if run.Failure != nil {
		return run.Status + ":" + run.Failure.Code + ":" + run.Failure.Message
	}
	if run.Error != "" {
		return run.Status + ":" + run.Error
	}
	return ""
}
func (s *Service) validBot(in BotInput) error {
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 160 || len(in.Identity) > 64<<10 || len(in.Title) > 160 || len(in.AvatarID) > 160 {
		return enginebridge.NewError("invalid_input", "invalid Bot name or identity")
	}
	for _, e := range s.bridge.Engines() {
		if e.ID == in.EngineRef && e.Features.Resume && e.Features.Inspect {
			return nil
		}
	}
	return enginebridge.NewError("engine_unavailable", "choose an available persistent execution engine")
}
func newBot(in BotInput) domain.Bot {
	return domain.Bot{ID: uuid.NewString(), Name: strings.TrimSpace(in.Name), Title: strings.TrimSpace(in.Title), AvatarID: in.AvatarID, OriginDefinitionID: in.OriginDefinitionID, Identity: in.Identity, EngineRef: in.EngineRef, Revision: 1, Active: true}
}
func addBot(st *domain.State, b domain.Bot) {
	st.Bots[b.ID] = b
	for id, c := range st.Conversations {
		if c.Kind == "group" {
			c.BotIDs = append(c.BotIDs, b.ID)
			st.Conversations[id] = c
		}
	}
}
func (s *Service) Create(in CreateInput) (domain.State, error) {
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 160 || len(in.Bots) > 32 || len(in.Instructions) > 64<<10 {
		return domain.State{}, enginebridge.NewError("invalid_input", "invalid Team name or member count")
	}
	names := map[string]bool{}
	for _, b := range in.Bots {
		if names[strings.ToLower(strings.TrimSpace(b.Name))] {
			return domain.State{}, enginebridge.NewError("invalid_input", "Bot names must be unique within a Team")
		}
		names[strings.ToLower(strings.TrimSpace(b.Name))] = true
		if err := s.validBot(b); err != nil {
			return domain.State{}, err
		}
	}
	st := domain.NewState(domain.Team{ID: uuid.NewString(), Name: strings.TrimSpace(in.Name), CreatedAt: time.Now().UTC(), Instructions: in.Instructions, OriginDefinitionID: in.OriginDefinitionID})
	group := domain.Conversation{ID: uuid.NewString(), Kind: "group", BotIDs: []string{}}
	st.Conversations[group.ID] = group
	st.Messages[group.ID] = []domain.Message{}
	for _, in := range in.Bots {
		addBot(&st, newBot(in))
	}
	if workspace := s.workspace(st.Team.ID); workspace != "" {
		if err := os.MkdirAll(workspace, 0700); err != nil {
			return domain.State{}, err
		}
	}
	if err := s.store.Create(st); err != nil {
		return domain.State{}, err
	}
	s.publish(st.Team.ID, Event{Type: "changed", TxSeq: 1})
	return st, nil
}
func (s *Service) AddBot(teamID string, in BotInput) (domain.Bot, error) {
	if err := s.validBot(in); err != nil {
		return domain.Bot{}, err
	}
	b := newBot(in)
	err := s.update(teamID, func(st *domain.State) error {
		if st.Team.Archived {
			return enginebridge.NewError("invalid_input", "Team is archived")
		}
		if len(st.Bots) >= 32 {
			return enginebridge.NewError("invalid_input", "Team member limit reached")
		}
		if err := uniqueBotName(*st, b.Name, ""); err != nil {
			return err
		}
		addBot(st, b)
		return nil
	})
	if err == nil {
		err = s.refreshSessionContexts(teamID, "")
	}
	return b, err
}
func (s *Service) UpdateBot(teamID, id string, in BotInput) error {
	if err := s.validBot(in); err != nil {
		return err
	}
	err := s.update(teamID, func(st *domain.State) error {
		b, ok := st.Bots[id]
		if !ok {
			return files.ErrNotFound
		}
		if err := uniqueBotName(*st, in.Name, id); err != nil {
			return err
		}
		if in.EngineRef != b.EngineRef {
			for _, r := range st.Runs {
				if r.BotID == id && !r.Terminal() {
					return enginebridge.NewError("busy", "finish or cancel this Bot's runs before changing engines")
				}
			}
		}
		if b.Identity != in.Identity || b.Title != in.Title || b.Name != strings.TrimSpace(in.Name) {
			b.Revision++
		}
		b.Name = strings.TrimSpace(in.Name)
		b.Title = strings.TrimSpace(in.Title)
		b.AvatarID = in.AvatarID
		b.Identity = in.Identity
		b.EngineRef = in.EngineRef
		st.Bots[id] = b
		return nil
	})
	if err == nil {
		err = s.refreshSessionContexts(teamID, id)
	}
	return err
}
func (s *Service) UpdateTeam(id, name string, archived *bool, instructions ...string) error {
	err := s.update(id, func(st *domain.State) error {
		if name != "" {
			if len(name) > 160 || strings.TrimSpace(name) == "" {
				return enginebridge.NewError("invalid_input", "Team name is too long")
			}
			st.Team.Name = strings.TrimSpace(name)
		}
		if len(instructions) > 0 {
			if len(instructions[0]) > 64<<10 {
				return enginebridge.NewError("invalid_input", "Team instructions are too long")
			}
			st.Team.Instructions = instructions[0]
		}
		if archived != nil {
			st.Team.Archived = *archived
		}
		return nil
	})
	if err == nil {
		err = s.refreshSessionContexts(id, "", true)
	}
	if err == nil && archived != nil && !*archived {
		if st, _, readErr := s.store.Read(id); readErr == nil {
			for _, r := range st.Runs {
				if !r.Terminal() {
					s.wake(id, r.ConversationID, r.BotID)
				}
			}
		}
	}
	return err
}
func enqueue(st *domain.State, cid string, targets, triggers []string) []string {
	ids := make([]string, 0, len(targets))
	for _, botID := range targets {
		st.Team.NextRun++
		id := uuid.NewString()
		st.Runs[id] = domain.Run{ID: id, Order: st.Team.NextRun, BotID: botID, ConversationID: cid, Triggers: append([]string{}, triggers...), Status: "queued", CreatedAt: time.Now().UTC()}
		ids = append(ids, id)
	}
	return ids
}
func targetBots(st *domain.State, c domain.Conversation, targets []string) ([]string, error) {
	if c.Kind == "direct" {
		if len(targets) > 0 && (len(targets) != 1 || targets[0] != c.BotID) {
			return nil, enginebridge.NewError("invalid_input", "private chat targets only its own Bot")
		}
		targets = []string{c.BotID}
	} else if len(targets) == 0 {
		return []string{domain.CoordinatorID}, nil
	}
	seen := map[string]bool{}
	for _, id := range targets {
		b, ok := st.Bots[id]
		if !ok || !b.Active || seen[id] {
			return nil, enginebridge.NewError("invalid_input", "invalid Bot target")
		}
		if c.Kind == "group" {
			member := false
			for _, bid := range c.BotIDs {
				if bid == id {
					member = true
				}
			}
			if !member {
				return nil, enginebridge.NewError("invalid_input", "Bot is not a group member")
			}
		}
		seen[id] = true
	}
	return targets, nil
}
func (s *Service) Post(teamID, cid string, content []domain.Block, targets []string) (domain.Message, []string, error) {
	if len(content) == 0 || len(content) > 64 {
		return domain.Message{}, nil, enginebridge.NewError("invalid_input", "a message is required")
	}
	present := false
	for _, b := range content {
		switch b.Type {
		case "text":
			present = present || strings.TrimSpace(b.Text) != ""
			if len(b.Text) > 512<<10 {
				return domain.Message{}, nil, enginebridge.NewError("input_too_large", "message is too large")
			}
		case "file", "image":
			present = true
			if b.Resource == nil || b.Resource.Handle == "" {
				return domain.Message{}, nil, enginebridge.NewError("invalid_input", "attachment reference is required")
			}
		default:
			return domain.Message{}, nil, enginebridge.NewError("unsupported", "unsupported message content")
		}
	}
	if !present {
		return domain.Message{}, nil, enginebridge.NewError("invalid_input", "a message is required")
	}
	var message domain.Message
	var runs []string
	var routed []string
	err := s.update(teamID, func(st *domain.State) error {
		if st.Team.Archived {
			return enginebridge.NewError("invalid_input", "Team is archived")
		}
		c, ok := st.Conversations[cid]
		if !ok {
			return files.ErrNotFound
		}
		ids, err := targetBots(st, c, targets)
		if err != nil {
			return err
		}
		routed = ids
		explicit := ids
		if c.Kind == "group" && len(targets) == 0 {
			explicit = []string{}
		}
		message = domain.Message{ID: uuid.NewString(), Seq: domain.Sequence(len(st.Messages[cid]) + 1), At: time.Now().UTC(), Sender: domain.Sender{Kind: "user", ID: "owner", Name: "User"}, Content: content, Targets: append([]string{}, explicit...)}
		st.Messages[cid] = append(st.Messages[cid], message)
		runs = enqueue(st, cid, ids, []string{message.ID})
		return nil
	})
	if err == nil {
		for _, botID := range routed {
			s.wake(teamID, cid, botID)
		}
	}
	return message, runs, err
}
func (s *Service) Retry(teamID, runID string) (string, error) {
	var next, cid, botID string
	err := s.update(teamID, func(st *domain.State) error {
		r, ok := st.Runs[runID]
		if !ok {
			return files.ErrNotFound
		}
		if !r.Terminal() && r.Status != "unknown" {
			return enginebridge.NewError("busy", "this attempt is still running")
		}
		if r.SupersededBy != "" {
			return enginebridge.NewError("invalid_input", "this attempt has already been replaced")
		}
		next = enqueue(st, r.ConversationID, []string{r.BotID}, r.Triggers)[0]
		newRun := st.Runs[next]
		newRun.MailIDs = append([]string{}, r.MailIDs...)
		st.Runs[next] = newRun
		r.SupersededBy = next
		st.Runs[runID] = r
		cid = r.ConversationID
		botID = r.BotID
		return nil
	})
	if err == nil {
		s.wake(teamID, cid, botID)
	}
	return next, err
}

// requestCancel settles a run that no engine can be asked about. A submission
// in progress keeps the request until its reference or its failure is stored.
func requestCancel(r domain.Run) domain.Run {
	if r.Ref == nil && r.Ingress == nil && r.Status != "submitting" {
		r.Status = "cancelled"
	} else {
		r.CancelRequested = true
	}
	return r
}

func (s *Service) Cancel(teamID, runID string) error {
	var cid, botID string
	err := s.update(teamID, func(st *domain.State) error {
		r, ok := st.Runs[runID]
		if !ok {
			return files.ErrNotFound
		}
		cid = r.ConversationID
		botID = r.BotID
		if r.Terminal() {
			return nil
		}
		st.Runs[runID] = requestCancel(r)
		return nil
	})
	if err == nil {
		s.wake(teamID, cid, botID)
	}
	return err
}
func (s *Service) Reset(teamID, cid, botID string) error {
	wakes := map[string]bool{}
	err := s.update(teamID, func(st *domain.State) error {
		conversation, ok := st.Conversations[cid]
		if !ok {
			return files.ErrNotFound
		}
		if botID == domain.CoordinatorID {
			if conversation.Kind != "group" {
				return files.ErrNotFound
			}
		} else {
			if _, err := targetBots(st, conversation, []string{botID}); err != nil {
				return err
			}
		}
		for id, r := range st.Runs {
			if r.BotID == botID && r.ConversationID == cid && !r.Terminal() {
				if r.BlocksContextReset() {
					return enginebridge.NewError("busy", "finish this conversation's attempts first")
				}
				if r.Status == "queued" && r.Ref == nil && r.Ingress == nil {
					// Safe queued inputs have not reached the engine. Plan their
					// delivery against the new context when they are dispatched.
					r.BindingID, r.Epoch, r.Delivery = "", 0, nil
					st.Runs[id] = r
					continue
				}
				if r.Status == "unknown" {
					r.SupersededBy = "context-reset"
					st.Runs[id] = r
					continue
				}
			}
		}
		for id, b := range st.Bindings {
			if b.BotID == botID && b.ConversationID == cid {
				b.Epoch++
				b.Session = enginebridge.SessionRef{}
				b.CoveredThrough = 0
				b.CoveredRanges = nil
				st.Bindings[id] = b
			}
		}
		for id, q := range st.Questions {
			if q.ConversationID == cid && q.State == "pending" && (q.Asker == botID || q.Recipient == botID) {
				q.State = "cancelled"
				q.Reason = "Execution context reset"
				st.Questions[id] = q
				if q.Asker != botID {
					appendMail(st, cid, domain.Sender{Kind: "system", ID: botID, Name: "Question status"}, q.Asker, "system", "Question "+id+" was cancelled because the recipient context was reset.", id, st.Mail[id].RootPublicMessageID)
					wakes[q.Asker] = true
				}
			}
		}
		return nil
	})
	if err == nil {
		s.wake(teamID, cid, botID)
		for id := range wakes {
			s.wake(teamID, cid, id)
		}
	}
	return err
}

// SubscribeAll multiplexes this account's Teams into its existing Host stream.
func (s *Service) SubscribeAll() (<-chan Event, func()) { return s.Subscribe("") }

func (s *Service) Subscribe(teamID string) (<-chan Event, func()) {
	ch := make(chan Event, 128)
	s.mu.Lock()
	if s.closed {
		close(ch)
		s.mu.Unlock()
		return ch, func() {}
	}
	if s.subs[teamID] == nil {
		s.subs[teamID] = map[chan Event]struct{}{}
	}
	s.subs[teamID][ch] = struct{}{}
	s.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if _, ok := s.subs[teamID][ch]; ok {
				delete(s.subs[teamID], ch)
				close(ch)
			}
		})
	}
}
func (s *Service) publish(teamID string, event Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	event.TeamID = teamID
	for _, key := range []string{teamID, ""} {
		for ch := range s.subs[key] {
			select {
			case ch <- event:
			default:
				close(ch)
				delete(s.subs[key], ch)
			}
		}
	}
}
func (s *Service) wake(teamID, cid, botID string) {
	key := teamID + "/" + cid + "/" + botID
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case <-s.teamStop(teamID).done:
		return
	default:
	}
	ch := s.workers[key]
	if ch == nil {
		ch = make(chan struct{}, 1)
		s.workers[key] = ch
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.worker(teamID, cid, botID, ch)
			s.mu.Lock()
			if s.workers[key] == ch {
				delete(s.workers, key)
			}
			s.mu.Unlock()
		}()
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}
func orderedRuns(st domain.State, cid, botID string) []domain.Run {
	out := []domain.Run{}
	for _, r := range st.Runs {
		if r.ConversationID == cid && r.BotID == botID && !r.Terminal() {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}
func (s *Service) runSession(ctx context.Context, teamID, runID string) (enginebridge.Session, domain.Run, error) {
	st, _, err := s.store.Read(teamID)
	if err != nil {
		return nil, domain.Run{}, err
	}
	r, ok := st.Runs[runID]
	if !ok || r.Ref == nil {
		return nil, r, enginebridge.NewError("unknown_outcome", "execution reference is unavailable")
	}
	session, err := s.openSession(ctx, teamID, r.ConversationID, r.BotID, &r.Ref.Session)
	return session, r, err
}
func (s *Service) Interactions(ctx context.Context, teamID, runID string) ([]enginebridge.Interaction, error) {
	session, r, err := s.runSession(ctx, teamID, runID)
	if err != nil {
		return nil, err
	}
	return session.PendingInteractions(ctx, *r.Ref)
}
func (s *Service) Answer(ctx context.Context, teamID, runID string, answer enginebridge.InteractionAnswer) error {
	session, r, err := s.runSession(ctx, teamID, runID)
	if err != nil {
		return err
	}
	if err = session.Answer(ctx, *r.Ref, answer); err == nil {
		s.wake(teamID, r.ConversationID, r.BotID)
	}
	return err
}
