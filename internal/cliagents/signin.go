package cliagents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"kami/harness/clock"
	"kami/internal/cliagents/driver"
)

type SignInState string

const (
	Installing    SignInState = "installing"
	WaitingForYou SignInState = "waiting"  // for the person to sign in on the page
	Checking      SignInState = "checking" // the code, or whose login it is
	SignInDone    SignInState = "done"
	SignInFailed  SignInState = "failed"
	SignInExpired SignInState = "expired"
)

// Reasons why an attempt failed, beside the codes of the drivers.
const (
	SignInCancelled = "cancelled"
	SameLogin       = "already_signed_in" // under the account SameAs
)

// SignInAttempt is what people see of a sign-in. It lives in the Host, so an app can be
// closed meanwhile and come back to it.
type SignInAttempt struct {
	ID        string      `json:"id"`
	CLI       CLI         `json:"cli"`
	AccountID string      `json:"accountId"`
	State     SignInState `json:"state"`
	URL       string      `json:"url,omitempty"`
	UserCode  string      `json:"userCode,omitempty"` // to type on the page
	NeedsCode bool        `json:"needsCode"`          // the page gives a code to bring back
	Error     string      `json:"error,omitempty"`
	Reason    string      `json:"reason,omitempty"`
	SameAs    string      `json:"sameAs,omitempty"`
	AskedAt   time.Time   `json:"askedAt"` // finds the message of a chat that asked for it
}

func (s SignInAttempt) ended() bool {
	return s.State == SignInDone || s.State == SignInFailed || s.State == SignInExpired
}

// SignInRequest names an account to sign in again, or a CLI to add an account of.
type SignInRequest struct {
	Account string
	Again   bool // the owner tries once more what did not work, so it was asked for before

	CLI         CLI
	Name, Note  string
	ForChannels bool

	// For OpenCode, which signs in to many services: its name for the service, a way to
	// sign in there or an API key, and answers that some ways ask for. Without a service
	// it is OpenCode's own.
	Service, Method, APIKey string
	Answer                  map[string]any
}

type attempt struct {
	view    SignInAttempt // guarded by the mutex of Accounts
	request SignInRequest
	cancel  context.CancelCauseFunc
	codes   chan string
	coded   bool // a code was given, so the CLI may have a new login
	endedAt time.Time
}

var (
	errReplaced  = errors.New("another sign-in for this account has begun")
	errCancelled = errors.New("the sign-in was cancelled")
	errTooLate   = errors.New("nobody signed in in time")

	ErrNoAttempt  = errors.New("there is no such sign-in")
	ErrNoCodeNow  = errors.New("this sign-in does not wait for a code")
	ErrOfSettings = errors.New("this account uses the API keys in Kami's model settings; change them there")
)

type sameLogin struct{ account Account }

func (s sameLogin) Error() string {
	return fmt.Sprintf("this login is already in Kami as %q, which stays as it is", s.account.Name)
}

// SignIn begins to sign an account in and returns at once. An attempt that is under way
// for the same account ends.
func (a *Accounts) SignIn(r SignInRequest) (SignInAttempt, error) {
	var account Account
	if r.Account != "" {
		var err error
		if account, err = a.account(r.Account); err != nil {
			return SignInAttempt{}, err
		}
		if account.Source != SignedIn {
			return SignInAttempt{}, ErrOfSettings
		}
	} else {
		spec, err := SpecOf(r.CLI)
		if err != nil {
			return SignInAttempt{}, err
		}
		if r.ForChannels && spec.Terminals {
			return SignInAttempt{}, errors.New(spec.Name + " cannot work for channels")
		}
		if _, err := a.Installs.Store.Update(func(s *State) error {
			account = NewAccount(r.CLI, strings.TrimSpace(r.Name), SignedIn)
			account.Note, account.ForChannels = r.Note, r.ForChannels
			if account.Name == "" {
				account.Name = freeName(s, spec.Name)
			}
			s.add(account)
			return nil
		}); err != nil {
			return SignInAttempt{}, err
		}
	}
	if account.CLI == OpenCode && r.Service == "" {
		r.Service = "opencode"
	}
	ctx, cancel := context.WithCancelCause(a.life)
	next := &attempt{request: r, cancel: cancel, codes: make(chan string, 1),
		view: SignInAttempt{ID: strings.ToLower(rand.Text()), CLI: account.CLI, AccountID: account.ID, State: Installing, AskedAt: clock.Now().UTC()}}

	a.mu.Lock()
	defer a.mu.Unlock()
	// The end of a cancelled attempt can have removed the account just now. From here on it
	// belongs to this one.
	if _, err := a.account(account.ID); err != nil {
		cancel(nil)
		return SignInAttempt{}, err
	}
	state := a.stateLocked(account.ID)
	before := state.attempt
	if r.Again && before != nil && before.view.State != SignInDone {
		next.view.AskedAt = before.view.AskedAt
	}
	if !a.goLocked(func() { defer cancel(nil); a.signIn(ctx, next, account) }) {
		cancel(nil)
		return SignInAttempt{}, context.Canceled
	}
	if before != nil {
		before.cancel(errReplaced)
	}
	for id, old := range a.attempts {
		if old.view.ended() && time.Since(old.endedAt) > a.timing.keep {
			delete(a.attempts, id)
		}
	}
	state.attempt, a.attempts[next.view.ID] = next, next
	a.tellLocked("agent.signin.started", next.view)
	return next.view, nil
}

func freeName(s *State, name string) string {
	for number := 1; ; number++ {
		candidate := name
		if number > 1 {
			candidate = fmt.Sprintf("%s %d", name, number)
		}
		if !slices.ContainsFunc(s.Accounts, func(a Account) bool { return a.Name == candidate }) {
			return candidate
		}
	}
}

// Attempt returns a sign-in that is under way or ended within the last hour.
func (a *Accounts) Attempt(id string) (SignInAttempt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if found := a.attempts[id]; found != nil {
		return found.view, nil
	}
	return SignInAttempt{}, ErrNoAttempt
}

// GiveCode passes on what the page gave: a code, or the address that it led to.
func (a *Accounts) GiveCode(id, code string) error {
	code = strings.TrimSpace(code)
	a.mu.Lock()
	defer a.mu.Unlock()
	found := a.attempts[id]
	switch {
	case found == nil:
		return ErrNoAttempt
	case found.view.State != WaitingForYou || !found.view.NeedsCode:
		return ErrNoCodeNow
	case code == "" || strings.ContainsAny(code, "\r\n"):
		return errors.New("that is not a code")
	}
	found.codes <- code // It has room, because the state lets only one through.
	found.view.State, found.coded = Checking, true
	return nil
}

// CancelSignIn ends an attempt. An account that never had a login goes with it.
func (a *Accounts) CancelSignIn(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	found := a.attempts[id]
	if found == nil {
		return ErrNoAttempt
	}
	found.cancel(errCancelled)
	return nil
}

// enter waits until nobody else changes the account's login. The CLI of the attempt before
// has ended by then.
func (a *Accounts) enter(ctx context.Context, id string) (leave func(), err error) {
	a.mu.Lock()
	door := a.stateLocked(id).door
	a.mu.Unlock()
	select {
	case door <- struct{}{}:
		return func() { <-door }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *Accounts) signIn(ctx context.Context, t *attempt, account Account) {
	leave, err := a.enter(ctx, account.ID)
	if errors.Is(context.Cause(ctx), errCancelled) && err != nil {
		// The account may go now, but not under the CLI of the attempt before.
		if leave, waited := a.enter(a.life, account.ID); waited == nil {
			defer leave()
		}
	}
	if err == nil {
		defer leave()
		_, err = a.Installs.Install(ctx, account.CLI)
	}
	if err == nil {
		// A slow download does not take from the time that people have.
		limited, stop := context.WithTimeoutCause(ctx, a.timing.signIn, errTooLate)
		defer stop()
		ctx = limited
		err = borrow(a.Installs, a.Environments, account, "sign-in", func(env driver.Environment, _ *Use) error { return a.signInWith(ctx, t, account, env) })
	}
	if ctx.Err() != nil && err != nil {
		err = context.Cause(ctx)
	}
	a.finish(t, account, err)
}

// signInWith does it in the account's own folder, because the conversations are there too.
func (a *Accounts) signInWith(ctx context.Context, t *attempt, account Account, env driver.Environment) error {
	cli := string(account.CLI)
	saved, err := driver.SaveLogin(ctx, cli, env)
	if err != nil {
		return err
	}
	err = driver.SignIn(ctx, cli, env, driver.SignInRequest{Codes: t.codes, Service: t.request.Service, Method: t.request.Method, APIKey: t.request.APIKey, Answer: t.request.Answer,
		Show: func(prompt driver.SignInPrompt) {
			a.mu.Lock()
			defer a.mu.Unlock()
			t.view.State, t.view.URL, t.view.UserCode, t.view.NeedsCode = WaitingForYou, prompt.URL, prompt.UserCode, prompt.NeedsCode
			a.tellLocked("agent.signin.link", t.view)
		}})
	if err != nil {
		a.mu.Lock()
		coded := t.coded
		a.mu.Unlock()
		if ctx.Err() == nil || !coded {
			return err // The CLI has left the earlier login in place.
		}
	}
	if err == nil {
		a.mu.Lock()
		t.view.State = Checking
		a.mu.Unlock()
		err = a.adopt(ctx, t, account, env)
	}
	// An end of the attempt or of Kami must not leave the account without its login.
	after, cancel := context.WithTimeout(context.WithoutCancel(ctx), askTime)
	defer cancel()
	if err != nil {
		if failure := saved.Restore(after, env); failure != nil {
			slog.Error("put an agent's login back", "account", account.ID, "error", failure)
			err = errors.Join(err, failure)
		}
		return err
	}
	if err := saved.Forget(after, env); err != nil {
		slog.Warn("remove the login before", "account", account.ID, "error", err)
	}
	return nil
}

// adopt looks whose login it is and saves that, unless another account has the same one.
func (a *Accounts) adopt(ctx context.Context, t *attempt, account Account, env driver.Environment) error {
	limited, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	who, err := driver.WhoAmI(limited, string(account.CLI), env)
	if err != nil {
		return err
	}
	if !who.SignedIn {
		return errors.New("the agent said that it had signed in, but it has no login")
	}
	login := &Login{Name: who.Name, Plan: who.Plan, At: clock.Now().UTC(), Keys: map[string]string{}}
	for service, key := range who.Keys {
		if key != "" {
			login.Keys[service] = digestOf(account.CLI, key)
		}
	}
	if t.request.APIKey != "" {
		login.Keys[t.request.Service] = digestOf(account.CLI, t.request.Service+"\x00"+t.request.APIKey)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err = a.Installs.Store.Update(func(s *State) error {
		// The digests of API keys given earlier: OpenCode does not tell those keys.
		if current, found := s.Account(account.ID); found && current.SignedIn() {
			for service, key := range current.Login.Keys {
				if _, still := who.Keys[service]; still && service != t.request.Service {
					login.Keys[service] = key
				}
			}
		}
		for _, other := range s.Accounts {
			if other.ID != account.ID && other.CLI == account.CLI && other.SignedIn() && login.shares(*other.Login) {
				return sameLogin{other}
			}
		}
		return s.change(account.ID, func(saved *Account) { saved.Login = login })
	})
	return err
}

func digestOf(cli CLI, key string) string {
	digest := sha256.Sum256([]byte(string(cli) + "\x00" + key))
	return hex.EncodeToString(digest[:])
}

// finish tells the end of an attempt. By now its CLI has ended.
func (a *Accounts) finish(t *attempt, account Account, err error) {
	var same sameLogin
	duplicate := errors.As(err, &same)
	if duplicate || errors.Is(err, errCancelled) {
		if removeErr := a.removeUnused(t, account); removeErr != nil {
			slog.Warn("remove an account without a login", "account", account.ID, "error", removeErr)
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	t.endedAt = time.Now()
	if err == nil {
		t.view.State = SignInDone
		a.loginChangedLocked(account.ID)
		a.tellLocked("agent.signin.completed", t.view)
		a.goLocked(func() { _, _ = a.askQuota(a.life, account) })
		a.goLocked(func() { a.refreshModels(account) })
		return
	}
	t.view.State, t.view.Error, t.view.Reason = SignInFailed, err.Error(), codeOf(err)
	name := "agent.signin.failed"
	switch {
	case duplicate:
		t.view.Reason, t.view.SameAs, t.view.Error = SameLogin, same.account.ID, same.Error()
	case errors.Is(err, errTooLate) || codeOf(err) == driver.SignInExpired:
		t.view.State, t.view.Reason, name = SignInExpired, driver.SignInExpired, "agent.signin.expired"
	case errors.Is(err, errCancelled) || errors.Is(err, errReplaced) || errors.Is(err, context.Canceled):
		t.view.Reason = SignInCancelled
	}
	a.tellLocked(name, t.view)
}

// loginChangedLocked drops what was known through the login before.
func (a *Accounts) loginChangedLocked(id string) {
	state := a.stateLocked(id)
	state.logins++
	state.signInNeeded, state.quota, state.quotaError, state.quotaTried, state.quotaReset, state.asking = false, driver.Quota{}, "", time.Time{}, time.Time{}, nil
}

// removeUnused removes an account that never had a login, with its folder, unless a newer
// attempt has begun to sign it in. It does not sign out: some vendors would then end the
// same login of the other account too.
func (a *Accounts) removeUnused(t *attempt, account Account) error {
	if removed, err := a.dropUnused(t, account); err != nil || !removed {
		return err
	}
	a.Models.forget(account.ID)
	return os.RemoveAll(a.Environments.Folders.Account(account))
}

// dropUnused holds the mutex throughout, so that no new attempt begins in between.
func (a *Accounts) dropUnused(t *attempt, account Account) (unused bool, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stateLocked(account.ID).attempt != t {
		return false, nil
	}
	if _, err := a.Installs.Store.Update(func(s *State) error {
		current, found := s.Account(account.ID)
		if unused = found && current.Login == nil && current.Source == SignedIn; unused {
			s.Accounts = slices.DeleteFunc(s.Accounts, func(a Account) bool { return a.ID == account.ID })
		}
		return nil
	}); err != nil || !unused {
		return false, err
	}
	delete(a.states, account.ID)
	a.tellLocked("agent.account.removed", AccountEvent{account.CLI, account.ID})
	return true, nil
}

// AccountEvent is sent as agent.account.signed_out and agent.account.removed, and as
// agent.signin.needed and agent.signin.restored when the vendor stops or begins again to
// take a login.
type AccountEvent struct {
	CLI       CLI    `json:"cli"`
	AccountID string `json:"accountId"`
}

// SignOut removes the login of an account and keeps its conversations. A sign-in that is
// under way ends.
func (a *Accounts) SignOut(ctx context.Context, id string) error {
	account, err := a.account(id)
	if err != nil {
		return err
	}
	if account.Source != SignedIn {
		return ErrOfSettings
	}
	a.mu.Lock()
	if last := a.stateLocked(id).attempt; last != nil {
		last.cancel(errReplaced)
	}
	a.mu.Unlock()
	leave, err := a.enter(ctx, id)
	if err != nil {
		return err
	}
	defer leave()
	if err := borrow(a.Installs, a.Environments, account, "sign-out", func(env driver.Environment, _ *Use) error {
		ctx, cancel := context.WithTimeout(ctx, askTime)
		defer cancel()
		return driver.SignOut(ctx, string(account.CLI), env)
	}); err != nil {
		return err
	}
	if _, err := a.Installs.Store.Update(func(s *State) error {
		return s.change(id, func(saved *Account) {
			if saved.Login != nil {
				saved.Login.Out = true
			}
		})
	}); err != nil {
		return err
	}
	a.Models.forget(id)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.loginChangedLocked(id)
	a.tellLocked("agent.account.signed_out", AccountEvent{account.CLI, id})
	return nil
}
