package cliagents

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
)

// Edit changes what the owner decides about an account: its name, its note and whether
// Kami may use it. nil leaves a value as it is.
type Edit struct {
	Name, Note *string
	Enabled    *bool
}

// Edit returns the account as it is afterwards.
func (a *Accounts) Edit(id string, edit Edit) (Account, error) {
	state, err := a.Installs.Store.Update(func(s *State) error {
		return s.change(id, func(account *Account) {
			if edit.Name != nil {
				account.Name = strings.TrimSpace(*edit.Name)
			}
			if edit.Note != nil {
				account.Note = strings.TrimSpace(*edit.Note)
			}
			if edit.Enabled != nil {
				account.Enabled = *edit.Enabled
			}
		})
	})
	if err != nil {
		return Account{}, err
	}
	account, _ := state.Account(id)
	a.changed(account)
	return account, nil
}

// Reorder sets the order in which Kami takes accounts. Those that are not named keep their
// order behind the others.
func (a *Accounts) Reorder(ids []string) error {
	_, err := a.Installs.Store.Update(func(s *State) error {
		place := map[string]int{}
		for at, id := range ids {
			if _, found := s.Account(id); !found {
				return ErrNoAccount
			}
			if _, twice := place[id]; twice {
				return errors.New("an account is named twice")
			}
			place[id] = at
		}
		slices.SortStableFunc(s.Accounts, func(x, y Account) int {
			at := func(account Account) int {
				if at, named := place[account.ID]; named {
					return at
				}
				return len(ids)
			}
			return at(x) - at(y)
		})
		return nil
	})
	if err != nil {
		return err
	}
	a.changed(Account{})
	return nil
}

// Remove signs an account out and deletes it with its folder, so also what the CLI
// recorded in it.
func (a *Accounts) Remove(ctx context.Context, id string) error {
	account, err := a.account(id)
	if err != nil {
		return err
	}
	if account.Source != SignedIn {
		return ErrOfSettings
	}
	if account.SignedIn() {
		if err := a.SignOut(ctx, id); err != nil {
			return err
		}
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
	if _, err := a.Installs.Store.Update(func(s *State) error {
		s.Accounts = slices.DeleteFunc(s.Accounts, func(a Account) bool { return a.ID == id })
		return nil
	}); err != nil {
		return err
	}
	a.Models.forget(id)
	a.mu.Lock()
	delete(a.states, id)
	a.tellLocked("agent.account.removed", AccountEvent{account.CLI, id})
	a.mu.Unlock()
	return os.RemoveAll(a.Environments.Folders.Account(account))
}

func (a *Accounts) changed(account Account) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tellLocked("agent.account.changed", AccountEvent{account.CLI, account.ID})
}
