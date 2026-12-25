package cliagents

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents/driver"
)

// QuotaChanged is sent as agent.quota.changed, and also as agent.quota.exhausted or
// agent.quota.reset when an account becomes used up or usable again.
type QuotaChanged struct {
	CLI       CLI          `json:"cli"`
	AccountID string       `json:"accountId"`
	Quota     driver.Quota `json:"quota"`
}

// quotaRead is a read that is under way. All who ask meanwhile wait for the same one.
type quotaRead struct {
	done chan struct{}
	err  error
}

// Quota returns what is left of an account. It asks the CLI if the last answer is older
// than a minute. After an error it also returns the last answer.
func (a *Accounts) Quota(ctx context.Context, id string) (driver.Quota, error) {
	account, err := a.account(id)
	if err != nil {
		return driver.Quota{}, err
	}
	a.mu.Lock()
	state := a.stateLocked(id)
	quota, complete := state.quota, state.quotaReset.IsZero()
	a.mu.Unlock()
	if complete && time.Since(quota.CheckedAt) <= a.timing.quota {
		return quota, nil
	}
	return a.askQuota(ctx, account)
}

func (a *Accounts) askQuota(ctx context.Context, account Account) (driver.Quota, error) {
	a.mu.Lock()
	state := a.stateLocked(account.ID)
	q := state.asking
	if q == nil {
		q = &quotaRead{done: make(chan struct{})}
		logins := state.logins
		if !a.goLocked(func() {
			quota, err := a.readQuota(account)
			a.mu.Lock()
			defer a.mu.Unlock()
			if q.err = err; state.asking == q {
				state.asking = nil
			}
			defer close(q.done)
			if state.logins != logins {
				return // It is about a login that is not there any more.
			}
			if err != nil {
				state.quotaError = err.Error()
				if codeOf(err) == driver.SignInNeeded {
					a.signInNeededLocked(account, true)
				}
				return
			}
			state.quotaError, state.quotaReset = "", time.Time{}
			a.signInNeededLocked(account, false)
			a.setQuotaLocked(account, quota)
		}) {
			a.mu.Unlock()
			return driver.Quota{}, context.Canceled
		}
		state.asking, state.quotaTried = q, time.Now()
	}
	a.mu.Unlock()
	select {
	case <-q.done:
	case <-ctx.Done():
		return driver.Quota{}, ctx.Err()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return state.quota, q.err
}

// signInNeededLocked keeps whether the vendor still takes the login, and tells a change.
func (a *Accounts) signInNeededLocked(account Account, needed bool) {
	state := a.stateLocked(account.ID)
	if state.signInNeeded == needed {
		return
	}
	state.signInNeeded = needed
	name := "agent.signin.restored"
	if needed {
		name = "agent.signin.needed"
	}
	a.tellLocked(name, AccountEvent{account.CLI, account.ID})
}

func (a *Accounts) readQuota(account Account) (quota driver.Quota, err error) {
	cli, err := driver.Of(string(account.CLI))
	if err != nil {
		return quota, err
	}
	err = borrow(a.Installs, a.Environments, account, "quota", func(env driver.Environment, _ *Use) error {
		ctx, cancel := context.WithTimeout(a.life, askTime)
		defer cancel()
		quota, err = cli.Quota(ctx, env)
		return err
	})
	return quota, err
}

func (a *Accounts) setQuotaLocked(account Account, quota driver.Quota) {
	state := a.stateLocked(account.ID)
	before := state.quota
	state.quota = quota
	before.CheckedAt = quota.CheckedAt
	if reflect.DeepEqual(before, quota) {
		return
	}
	change := QuotaChanged{CLI: account.CLI, AccountID: account.ID, Quota: quota}
	a.tellLocked("agent.quota.changed", change)
	switch {
	case quota.Blocked && !before.Blocked:
		a.tellLocked("agent.quota.exhausted", change)
	case before.Blocked && !quota.Blocked:
		a.tellLocked("agent.quota.reset", change)
	}
}

// joined adds what a CLI said during a run, which can be about one window of several. An
// account that is used up stays so until that window is told again or its time has come. A
// full window of a single model is not why it was used up. Used-up credits also block an
// account, with no full window, so news of single models alone does not end that.
// A window that has begun again since is left out, and reset is when it did: what was
// known of it is over.
func joined(before, told driver.Quota) (quota driver.Quota, reset time.Time) {
	quota = told
	if quota.Plan == "" {
		quota.Plan = before.Plan
	}
	quota.Windows = slices.Clone(told.Windows)
	onlyModels := !slices.ContainsFunc(told.Windows, func(w driver.Window) bool { return !w.Partial })
	full, over := false, false // whether an account window is still full, and whether a full one began again
	for _, window := range before.Windows {
		if slices.ContainsFunc(told.Windows, func(w driver.Window) bool { return w.Name == window.Name }) {
			continue
		}
		if !window.ResetsAt.IsZero() && !window.ResetsAt.After(told.CheckedAt) {
			if window.ResetsAt.After(reset) {
				reset = window.ResetsAt
			}
			over = over || !window.Partial && window.UsedPercent >= 100
			continue
		}
		quota.Windows = append(quota.Windows, window)
		full = full || !window.Partial && window.UsedPercent >= 100 && !window.ResetsAt.IsZero()
	}
	quota.Blocked = told.Blocked || before.Blocked && (full || onlyModels && !over)
	slices.SortFunc(quota.Windows, func(a, b driver.Window) int { return strings.Compare(a.Name, b.Name) })
	quota.Known = len(quota.Windows) > 0
	return quota, reset
}

// quotaDue says that nothing is known yet, or that a window has begun again since the last
// answer. After a failure it waits.
func (s *accountState) quotaDue(now time.Time, retry time.Duration) bool {
	if !s.quotaReset.IsZero() && s.quotaTried.Before(s.quotaReset) {
		return true
	}
	due := s.quota.CheckedAt.IsZero() || !s.quotaReset.IsZero()
	for _, window := range s.quota.Windows {
		if window.ResetsAt.After(s.quota.CheckedAt) && !window.ResetsAt.After(now) {
			due = true
			if s.quotaTried.Before(window.ResetsAt) {
				return true
			}
		}
	}
	return due && now.Sub(s.quotaTried) >= retry
}

// Observe takes from the events of a run what they tell about its account.
func (a *Accounts) Observe(id string, event driver.Event) {
	account, err := a.account(id)
	if err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	state := a.stateLocked(id)
	if event.Kind == driver.QuotaChanged && event.Quota != nil {
		quota, reset := joined(state.quota, *event.Quota)
		if reset.After(state.quotaReset) {
			state.quotaReset = reset
		}
		a.setQuotaLocked(account, quota)
	}
	if event.Kind != driver.TurnEnded {
		return
	}
	switch {
	case event.Outcome == driver.Completed:
		a.signInNeededLocked(account, false)
	case event.Failure == nil:
	case event.Failure.Code == driver.SignInNeeded:
		a.signInNeededLocked(account, true)
	case event.Failure.Code == driver.ModelUnavailable:
		a.goLocked(func() { a.refreshModels(account) })
	}
}

// RunEnded reads the quota again, which a run has always changed.
func (a *Accounts) RunEnded(id string) {
	account, err := a.account(id)
	if err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.goLocked(func() { _, _ = a.askQuota(a.life, account) })
}

func codeOf(err error) string {
	var failure *enginebridge.Error
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ""
}
