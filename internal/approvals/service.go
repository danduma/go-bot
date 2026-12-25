// Package approvals holds changes that cannot be undone until the owner allows
// them, and then makes each one itself, once.
//
// For the parts of Kami that use it:
//
//   - Open, then Register one Action per kind of change, then Start. Close on exit.
//   - Whoever wants a change calls Create and gives the agent WaitText at once.
//     The outcome arrives through Options.Report, also after a restart.
//   - A kind whose requests the owner can edit before allowing them also calls
//     RegisterEdit.
//   - The owner answers through Handler, or AnswerTyped when that is switched on.
//     Only the owner's own client may reach these two and SetTypedYes. Never offer
//     them to agents, plugins, channels or app pages.
//   - Stopping a task, deleting a chat and switching a connection back to "Only
//     read" call Withdraw.
package approvals

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/internal/cards"
)

// WaitText is what an agent gets back when its change has to wait.
const WaitText = "Waiting for the owner; the outcome will arrive as a message"

// States of a request.
const (
	Waiting = "waiting" // for the owner
	Allowed = "allowed" // being carried out, or about to be
	Refused = "refused" // by the owner, or withdrawn; see AnsweredBy
	Done    = "done"
	Failed  = "failed"  // nothing was changed
	Unclear = "unclear" // it may or may not have been made; it is not tried again
)

// What answered a request.
const (
	ByButton     = "button"
	ByTyping     = "typed"
	ByWithdrawal = "withdrawn"
)

var (
	ErrInvalid  = errors.New("invalid_request")
	ErrNotFound = errors.New("not_found")
	// ErrAnswered: another answer came first, or the request was withdrawn.
	ErrAnswered = errors.New("already_answered")
	// ErrChanged: the answer is for an older version of the card.
	ErrChanged = errors.New("request_changed")
	// ErrNotMade is wrapped by an Action that knows it changed nothing.
	ErrNotMade = errors.New("nothing was changed")
)

// Origin says where a request comes from. Its outcome goes to Chat.
type Origin struct {
	Chat       string `json:"chat"`
	Task       string `json:"task,omitempty"`
	Job        string `json:"job,omitempty"`
	Duty       string `json:"duty,omitempty"`
	Connection string `json:"connection,omitempty"`
	// AskFirst: a duty behind this work wants the owner asked before every change. The
	// Host keeps that for the work that goes on after the outcome.
	AskFirst bool `json:"-"`
	// Duties are all duties behind this work, with their notes' paths. Duty is the one
	// that the owner is told of.
	Duties []string `json:"-"`
}

// Card is one version of what the owner is asked.
type Card struct {
	Title  string `json:"title"`
	Reason string `json:"reason,omitempty"` // The agent's own words: a claim, not a fact.
	Detail string `json:"detail,omitempty"` // The exact request, written by the Host.
	// Payload is what the Action needs to do exactly what Detail shows. Clients never
	// get it. Get and Waiting leave it out, and it is deleted when it has been used.
	Payload []byte `json:"-"`
}

// Draft is a request that has not been saved.
type Draft struct {
	Kind string `json:"kind"` // Names the Action.
	Origin
	Card
}

// Request is a saved request. Times are Unix milliseconds.
type Request struct {
	ID string `json:"id"`
	Draft
	Hash       string `json:"hash"` // Of this version; an answer has to name it.
	State      string `json:"state"`
	AnsweredBy string `json:"answeredBy,omitempty"`
	Outcome    string `json:"outcome,omitempty"`
	CreatedAt  int64  `json:"createdAt"`
	ShownAt    int64  `json:"shownAt"` // When this version of the card appeared.
	AnsweredAt int64  `json:"answeredAt,omitempty"`
	FinishedAt int64  `json:"finishedAt,omitempty"`
}

// Action makes one allowed change and says what came of it. It is called once per
// request. An error that wraps ErrNotMade means that nothing was changed; after any
// other error, such as a lost connection, nobody knows, and the owner is told so.
// It sets its own time limit and stops when ctx ends.
type Action func(ctx context.Context, r Request) (outcome string, err error)

// Edit writes the text that the owner sends into a request, which comes with its
// Payload, and returns the complete new card. It gives cards.ErrAddress for a wrong
// recipient and ErrInvalid for a request that is not a draft.
type Edit func(r Request, text cards.DraftText) (Card, error)

type Options struct {
	Path string // SQLite file
	// Report delivers a finished request to its chat. It is called one at a time and
	// again after an error or a restart, so the receiver ignores a request ID it
	// already has. A chat that no longer exists is not an error.
	Report func(context.Context, Request) error
	// Changed is called after every saved step. added marks a new request, which is
	// worth a notification. Optional.
	Changed func(r Request, added bool)
	Log     *slog.Logger
}

type Service struct {
	options    Options
	db         *sql.DB
	retryAfter time.Duration // before a report that failed

	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex // guards the fields below
	actions map[string]Action
	edits   map[string]Edit
	private map[string]bool
	started bool
	closed  bool
	work    sync.WaitGroup

	reporting sync.Mutex // held while reports are delivered; guards retry
	retry     *time.Timer
}

// Open reads the saved requests. One that was being carried out when the Host
// stopped becomes unclear.
func Open(options Options) (*Service, error) {
	if options.Report == nil {
		return nil, errors.New("approvals need somewhere to report")
	}
	if options.Changed == nil {
		options.Changed = func(Request, bool) {}
	}
	options.Log = cmp.Or(options.Log, slog.Default())
	db, err := openDatabase(options.Path)
	if err != nil {
		return nil, err
	}
	s := &Service{options: options, db: db, retryAfter: time.Minute, actions: map[string]Action{}, edits: map[string]Edit{}, private: map[string]bool{}}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return s, nil
}

// Register names the Action for a kind of change. Do this before Start.
func (s *Service) Register(kind string, action Action) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.actions[kind] = action
}

// RegisterEdit lets the owner edit a kind of change before allowing it. Do this
// before Start.
func (s *Service) RegisterEdit(kind string, edit Edit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.edits[kind] = edit
}

// RegisterPrivate is Register for a change whose card shows what must not be kept.
// The text of the card is deleted once its outcome was reported. Its Report should
// not repeat that text either.
func (s *Service) RegisterPrivate(kind string, action Action) {
	s.Register(kind, action)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.private[kind] = true
}

func (s *Service) isPrivate(kind string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.private[kind]
}

func (s *Service) edit(kind string) Edit {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.edits[kind]
}

func (s *Service) action(kind string) Action {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.actions[kind]
}

// Start carries out what was allowed but not begun before a restart, and delivers
// the reports that are still owed.
func (s *Service) Start() error {
	allowed, err := s.list("state=? AND started=0", Allowed)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.started = true
	s.mu.Unlock()
	for _, r := range allowed {
		s.background(func() { s.carryOut(r.ID) })
	}
	s.background(s.report)
	return nil
}

// Close waits for the changes being made. When ctx ends it interrupts them.
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	stop := context.AfterFunc(ctx, s.cancel)
	s.work.Wait()
	stop()
	s.cancel()
	return s.db.Close()
}

// background does nothing before Start and after Close: the next Start finds the
// same work in the database.
func (s *Service) background(work func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.closed {
		return
	}
	release := clock.Hold()
	s.work.Go(func() {
		defer release()
		work()
	})
}

// Create saves a request and shows it to the owner.
func (s *Service) Create(in Draft) (Request, error) {
	in.Card = in.Card.clean()
	switch {
	case s.action(in.Kind) == nil:
		return Request{}, fmt.Errorf("%w: unknown kind %q", ErrInvalid, in.Kind)
	case in.Chat == "":
		return Request{}, fmt.Errorf("%w: a request belongs to a chat", ErrInvalid)
	case in.Title == "":
		return Request{}, fmt.Errorf("%w: a request needs a title", ErrInvalid)
	}
	now := clock.Now().UnixMilli()
	r := Request{ID: uuid.NewString(), Draft: in, Hash: in.fingerprint(), State: Waiting, CreatedAt: now, ShownAt: now}
	if err := s.insert(r); err != nil {
		return Request{}, err
	}
	s.options.Changed(r, true)
	return r, nil
}

// Revise replaces the card of a waiting request, such as a draft that was edited.
// Answers to the version before it no longer count. card is complete, with Payload.
func (s *Service) Revise(id, hash string, card Card) (Request, error) {
	r, err := s.Get(id)
	if err != nil {
		return r, err
	}
	next := r
	if next.Card = card.clean(); next.Title == "" {
		return r, fmt.Errorf("%w: a request needs a title", ErrInvalid)
	}
	next.Hash, next.ShownAt = next.fingerprint(), clock.Now().UnixMilli()
	changed, err := s.update("UPDATE requests SET title=?,reason=?,detail=?,payload=?,hash=?,shown=? WHERE id=? AND state=? AND hash=?",
		next.Title, next.Reason, next.Detail, next.Payload, next.Hash, next.ShownAt, id, Waiting, hash)
	if err != nil {
		return r, err
	}
	if !changed {
		return s.late(id)
	}
	s.options.Changed(next, false)
	return next, nil
}

// Answer records what the owner decided about the version of the card with this
// hash. The first answer counts; the same answer again is not an error. With
// ErrAnswered and ErrChanged it also returns the request as it is now.
func (s *Service) Answer(id, hash string, allow bool) (Request, error) {
	return s.answer(id, hash, allow, ByButton)
}

func (s *Service) answer(id, hash string, allow bool, by string) (Request, error) {
	now := clock.Now().UnixMilli()
	query, args := "UPDATE requests SET state=?,answered_by=?,answered=? WHERE id=? AND state=? AND hash=?", []any{Allowed, by, now, id, Waiting, hash}
	if !allow {
		query = "UPDATE requests SET state=?,answered_by=?,answered=?,finished=?,payload=NULL WHERE id=? AND state=? AND hash=?"
		args = []any{Refused, by, now, now, id, Waiting, hash}
	}
	changed, err := s.update(query, args...)
	if err != nil {
		return Request{}, err
	}
	if !changed {
		return s.repeated(id, hash, allow)
	}
	return s.answered(id, allow)
}

// AnswerEdited allows a request with the text that the owner sent, which was made
// from the card with this hash. The edit and the answer are saved in one step, so
// nothing else can be sent in between. Its errors are those of Answer and Edit.
func (s *Service) AnswerEdited(id, hash string, text cards.DraftText) (Request, error) {
	list, err := s.read("payload", "id=?", id)
	if err != nil {
		return Request{}, err
	}
	if len(list) == 0 {
		return Request{}, ErrNotFound
	}
	r, sent := list[0], editedHash(hash, text)
	if r.State != Waiting || r.Hash != hash {
		return s.repeated(id, sent, true)
	}
	edit := s.edit(r.Kind)
	if edit == nil {
		return Request{}, fmt.Errorf("%w: this change cannot be edited", ErrInvalid)
	}
	card, err := edit(r, text)
	if err != nil {
		return Request{}, err
	}
	card = card.clean()
	changed, err := s.update("UPDATE requests SET title=?,reason=?,detail=?,payload=?,hash=?,state=?,answered_by=?,answered=? WHERE id=? AND state=? AND hash=?",
		card.Title, card.Reason, card.Detail, card.Payload, sent, Allowed, ByButton, clock.Now().UnixMilli(), id, Waiting, hash)
	if err != nil {
		return Request{}, err
	}
	if !changed {
		return s.repeated(id, sent, true)
	}
	return s.answered(id, true)
}

// repeated accepts an answer that was already given, and otherwise says why it
// came too late.
func (s *Service) repeated(id, hash string, allow bool) (Request, error) {
	r, err := s.late(id)
	if errors.Is(err, ErrAnswered) && r.Hash == hash && r.AnsweredBy != ByWithdrawal && allow == (r.State != Refused) {
		return r, nil
	}
	return r, err
}

// answered goes on after an answer was saved.
func (s *Service) answered(id string, allow bool) (Request, error) {
	r, err := s.Get(id)
	if err == nil {
		s.options.Changed(r, false)
	}
	// The answer is saved, so it takes effect even if it could not be read back.
	if allow {
		s.background(func() { s.carryOut(id) })
	} else {
		s.background(s.report)
	}
	return r, err
}

// late explains why a waiting request with a certain hash was not there.
func (s *Service) late(id string) (Request, error) {
	r, err := s.Get(id)
	switch {
	case err != nil:
		return r, err
	case r.State == Waiting:
		return r, ErrChanged
	default:
		return r, ErrAnswered
	}
}

// Withdraw takes back the requests that match every field set in which. Those that
// are already being carried out go on. why is reported as their outcome.
func (s *Service) Withdraw(which Origin, why string) error {
	where, args := []string{}, []any{}
	for _, field := range []struct{ column, value string }{{"chat", which.Chat}, {"task", which.Task}, {"job", which.Job}, {"duty", which.Duty}, {"connection", which.Connection}} {
		if field.value != "" {
			where, args = append(where, field.column+"=?"), append(args, field.value)
		}
	}
	if len(where) == 0 {
		return fmt.Errorf("%w: say which requests to withdraw", ErrInvalid)
	}
	const open = "(state='" + Waiting + "' OR state='" + Allowed + "' AND started=0)"
	list, err := s.list(open+" AND "+strings.Join(where, " AND "), args...)
	if err != nil {
		return err
	}
	now := clock.Now().UnixMilli()
	for _, r := range list {
		changed, err := s.update("UPDATE requests SET state=?,answered_by=?,answered=?,finished=?,outcome=?,payload=NULL WHERE id=? AND "+open,
			Refused, ByWithdrawal, now, now, why, r.ID)
		if err != nil {
			return err
		}
		if changed {
			r.State, r.AnsweredBy, r.AnsweredAt, r.FinishedAt, r.Outcome = Refused, ByWithdrawal, now, now, why
			s.options.Changed(r, false)
		}
	}
	s.background(s.report)
	return nil
}

// carryOut makes one allowed change. Marking it as begun comes first and works
// only once, so no request is carried out twice.
func (s *Service) carryOut(id string) {
	r, err := s.Get(id)
	if err == nil {
		r.Payload, err = s.payload(id)
	}
	begun := false
	if err == nil {
		begun, err = s.update("UPDATE requests SET started=? WHERE id=? AND state=? AND started=0", clock.Now().UnixMilli(), id, Allowed)
	}
	if err != nil {
		s.options.Log.Error("begin an allowed change", "request", id, "error", err)
	}
	if !begun {
		return
	}
	outcome, err := "", fmt.Errorf("%w: this part of Kami is no longer there", ErrNotMade)
	if action := s.action(r.Kind); action != nil {
		outcome, err = action(s.ctx, r)
	}
	r.State, r.Outcome, r.FinishedAt, r.Payload = Done, outcome, clock.Now().UnixMilli(), nil
	if err != nil {
		if r.State, r.Outcome = Unclear, err.Error(); errors.Is(err, ErrNotMade) {
			r.State = Failed
		}
	}
	if _, err := s.update("UPDATE requests SET state=?,outcome=?,finished=?,payload=NULL WHERE id=?", r.State, r.Outcome, r.FinishedAt, id); err != nil {
		// It stays begun, so the next start reports it as unclear.
		s.options.Log.Error("save the outcome of a change", "request", id, "state", r.State, "error", err)
		return
	}
	s.options.Changed(r, false)
	s.report()
}

// report delivers every outcome that has not arrived yet, oldest first.
func (s *Service) report() {
	s.reporting.Lock()
	defer s.reporting.Unlock()
	list, err := s.list("finished>0 AND reported=0")
	for _, r := range list {
		failure := s.options.Report(s.ctx, r)
		if failure == nil {
			query := "UPDATE requests SET reported=1 WHERE id=?"
			if s.isPrivate(r.Kind) {
				query = "UPDATE requests SET reported=1,reason='',detail='' WHERE id=?"
			}
			_, failure = s.update(query, r.ID)
		}
		err = errors.Join(err, failure)
	}
	if err != nil {
		s.options.Log.Warn("report the outcome of a request; trying again later", "error", err)
		if s.retry != nil {
			s.retry.Stop()
		}
		s.retry = time.AfterFunc(s.retryAfter, func() { s.background(s.report) })
	}
}

// AnswerTyped allows the only request waiting in a chat when the owner typed just
// "yes" after it appeared, and the owner has switched this on. It reports whether
// that happened; if not, the text is an ordinary message.
//
// The caller passes only what the owner typed in a Kami app, with the time the Host
// received it: nothing from channels, and nothing an agent wrote.
func (s *Service) AnswerTyped(chat, text string, at time.Time) (Request, bool, error) {
	if !slices.Contains(yes, strings.ToLower(strings.Trim(text, " \t\r\n\u00a0\u202f.!。！"))) {
		return Request{}, false, nil
	}
	if on, err := s.TypedYes(); err != nil || !on {
		return Request{}, false, err
	}
	list, err := s.list("state=? AND chat=?", Waiting, chat)
	if err != nil || len(list) != 1 || at.UnixMilli() < list[0].ShownAt {
		return Request{}, false, err
	}
	r, err := s.answer(list[0].ID, list[0].Hash, true, ByTyping)
	if errors.Is(err, ErrAnswered) || errors.Is(err, ErrChanged) {
		return Request{}, false, nil // Something else happened to it just now.
	}
	return r, err == nil, err
}

// yes in the languages of the apps: English, Chinese, Spanish, Portuguese, French,
// German, Japanese and Korean.
var yes = []string{"yes", "是", "是的", "sí", "si", "sim", "oui", "ja", "はい", "네", "예"}
