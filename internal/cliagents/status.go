package cliagents

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"kami/internal/cliagents/driver"
)

// AccountsOptions are what Accounts needs from the Host.
type AccountsOptions struct {
	Installs     *Installs
	Environments Environments
	Models       *ModelLists
	// Tell gets the named events, in order. It must not call Accounts.
	Tell func(name string, data any)
}

// Accounts knows of each account whether it is signed in, what is left of its quota and
// which models it offers. It also signs accounts in and out. Nobody waits for it in vain:
// what a CLI does not answer in time stays as it was.
type Accounts struct {
	AccountsOptions
	life    context.Context
	end     context.CancelFunc
	timing  accountTiming
	working sync.WaitGroup

	mu       sync.Mutex
	closed   bool
	states   map[string]*accountState
	attempts map[string]*attempt
}

// accountTiming holds waits for programs, vendors and people, so it is in real time.
type accountTiming struct {
	look   time.Duration // between two looks at what is due
	retry  time.Duration // after something that is due has failed
	models time.Duration // before a list is read again
	quota  time.Duration // for which an answer counts as new
	signIn time.Duration // for a person to sign in
	keep   time.Duration // for an attempt that has ended
}

var usualAccountTiming = accountTiming{look: time.Minute, retry: 15 * time.Minute, models: 24 * time.Hour,
	quota: time.Minute, signIn: 15 * time.Minute, keep: time.Hour}

type accountState struct {
	door    chan struct{} // held by whoever changes the login
	logins  int           // how often it has changed since Kami started
	attempt *attempt      // the last one

	signInNeeded bool // the vendor does not take the login any more
	quota        driver.Quota
	quotaError   string
	quotaTried   time.Time
	quotaReset   time.Time // when a window began again of which nothing was read since
	asking       *quotaRead
}

// OpenAccounts starts to look after the accounts. Call Close to end that.
func OpenAccounts(ctx context.Context, o AccountsOptions) *Accounts {
	return openAccounts(ctx, o, usualAccountTiming)
}

func openAccounts(ctx context.Context, o AccountsOptions, timing accountTiming) *Accounts {
	a := &Accounts{AccountsOptions: o, timing: timing, states: map[string]*accountState{}, attempts: map[string]*attempt{}}
	a.life, a.end = context.WithCancel(ctx)
	a.working.Go(a.run)
	return a
}

// Close ends the sign-ins that are under way and waits until no CLI runs for it any more.
func (a *Accounts) Close() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	a.end()
	a.working.Wait()
}

// goLocked does work that Close waits for. It returns false after Close.
func (a *Accounts) goLocked(work func()) bool {
	if a.closed {
		return false
	}
	a.working.Go(work)
	return true
}

func (a *Accounts) tellLocked(name string, data any) {
	if a.Tell != nil {
		a.Tell(name, data)
	}
}

func (a *Accounts) stateLocked(id string) *accountState {
	state := a.states[id]
	if state == nil {
		state = &accountState{door: make(chan struct{}, 1)}
		a.states[id] = state
	}
	return state
}

func (a *Accounts) account(id string) (Account, error) {
	state, err := a.Installs.Store.Read()
	if err != nil {
		return Account{}, err
	}
	account, found := state.Account(id)
	if !found {
		return account, ErrNoAccount
	}
	return account, nil
}

// run reads again what is due: the models each day, and the quota when a limit has begun
// anew. After the start of the Host both are due.
func (a *Accounts) run() {
	for {
		state, err := a.Installs.Store.Read()
		if err != nil {
			slog.Error("read the agents' accounts", "error", err)
		}
		for _, account := range state.Accounts {
			if !account.Enabled || !account.SignedIn() || state.Installed[account.CLI].Version == "" {
				continue
			}
			if a.life.Err() != nil {
				return
			}
			a.mu.Lock()
			quota := a.stateLocked(account.ID).quotaDue(time.Now(), a.timing.retry)
			a.mu.Unlock()
			if quota {
				if _, err := a.askQuota(a.life, account); err != nil && a.life.Err() == nil {
					slog.Warn("read what is left of an agent's quota", "account", account.ID, "error", err)
				}
			}
			if a.Models.due(account.ID, a.timing.models, a.timing.retry) {
				a.refreshModels(account)
			}
		}
		select {
		case <-a.life.Done():
			return
		case <-time.After(a.timing.look):
		}
	}
}

func (a *Accounts) refreshModels(account Account) {
	change, err := a.Models.refresh(a.life, account)
	if err != nil {
		if a.life.Err() == nil {
			slog.Warn("read an agent's models", "account", account.ID, "error", err)
		}
		return
	}
	if change.same {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tellLocked("agent.models.changed", change)
}

// Process returns what a driver starts the processes of a session from. After a new
// sign-in a process counts as outdated, because it still works with the login before: one
// that has nothing to do is then replaced before its next turn, and a busy one after its
// turn.
func (a *Accounts) Process(session Session) func(context.Context) (driver.Lease, error) {
	return func(context.Context) (driver.Lease, error) {
		use, err := a.Installs.Use(session.Account.CLI)
		if err != nil {
			return driver.Lease{}, err
		}
		logins := func() int {
			a.mu.Lock()
			defer a.mu.Unlock()
			return a.stateLocked(session.Account.ID).logins
		}
		before := logins()
		session.Version = use.Version
		env, err := a.Environments.Open(session)
		if err != nil {
			use.Done()
			return driver.Lease{}, err
		}
		return driver.Lease{Environment: env, Done: use.Done, Outdated: func() bool { return logins() != before || use.Outdated() }}, nil
	}
}

// AccountStatus is an account with all that is known of it.
type AccountStatus struct {
	Account    Account        `json:"account"`
	SignedIn   bool           `json:"signedIn"` // false too if the vendor does not take the login any more
	Quota      driver.Quota   `json:"quota"`
	QuotaError string         `json:"quotaError,omitempty"` // why Quota is not newer
	Models     []driver.Model `json:"models"`
	SignIn     *SignInAttempt `json:"signIn,omitempty"` // the last one
}

// Status lists the accounts in the owner's order. It asks no CLI.
func (a *Accounts) Status() ([]AccountStatus, error) {
	saved, err := a.Installs.Store.Read()
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	all := make([]AccountStatus, 0, len(saved.Accounts))
	for _, account := range saved.Accounts {
		state := a.stateLocked(account.ID)
		if account.Login != nil {
			login := *account.Login
			login.Keys, account.Login = nil, &login // It is of no use to people.
		}
		status := AccountStatus{Account: account, SignedIn: account.SignedIn() && !state.signInNeeded, Quota: state.quota, QuotaError: state.quotaError, Models: a.Models.List(account.ID)}
		if state.attempt != nil {
			view := state.attempt.view
			status.SignIn = &view
		}
		all = append(all, status)
	}
	return all, nil
}
