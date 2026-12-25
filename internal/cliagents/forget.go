package cliagents

import (
	"context"
	"errors"

	"kami/internal/cliagents/driver"
)

// Forget deletes one conversation from an account's folder and touches nothing else there.
func (m *Manager) Forget(ctx context.Context, accountID, conversation string) error {
	a := m.Accounts
	account, err := a.account(accountID)
	if errors.Is(err, ErrNoAccount) {
		return nil // Its folder went with the account.
	} else if err != nil {
		return err
	}
	return borrow(a.Installs, a.Environments, account, "forget", func(env driver.Environment, _ *Use) error {
		ctx, cancel := context.WithTimeout(ctx, askTime)
		defer cancel()
		return driver.Forget(ctx, string(account.CLI), env, conversation)
	})
}
