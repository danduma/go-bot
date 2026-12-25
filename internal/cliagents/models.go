package cliagents

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"kami/internal/cliagents/driver"
)

// ModelsChanged is published after a successful account catalogue reload. The
// complete list also carries name and effort changes that do not change its IDs.
type ModelsChanged struct {
	CLI       CLI            `json:"cli"`
	AccountID string         `json:"accountId"`
	Version   string         `json:"version"`
	Models    []driver.Model `json:"models"`
	Added     []driver.Model `json:"added"`
	Removed   []driver.Model `json:"removed"`
}

// ModelLists keeps the last good catalogue of each account. Discovery runs in
// that account's environment, using a lease on the selected executable.
type ModelLists struct {
	installs     *Installs
	environments Environments
	mu           sync.Mutex
	lists        map[string][]driver.Model
}

func NewModelLists(installs *Installs, environments Environments) *ModelLists {
	return &ModelLists{installs: installs, environments: environments, lists: map[string][]driver.Model{}}
}

func copyModels(models []driver.Model) []driver.Model {
	copy := slices.Clone(models)
	for index := range copy {
		copy[index].Efforts = slices.Clone(copy[index].Efforts)
	}
	return copy
}

func (m *ModelLists) List(account string) []driver.Model {
	m.mu.Lock()
	defer m.mu.Unlock()
	return copyModels(m.lists[account])
}

// Refresh tries every account, even if one is signed out or cannot answer. Failed
// reads leave their previous lists alone and are reported to the caller.
func (m *ModelLists) Refresh(ctx context.Context, cli CLI) ([]ModelsChanged, error) {
	state, err := m.installs.Store.Read()
	if err != nil {
		return nil, err
	}
	var changes []ModelsChanged
	for _, account := range state.Accounts {
		if account.CLI != cli {
			continue
		}
		change, failure := m.refresh(ctx, account)
		if failure != nil {
			err = errors.Join(err, fmt.Errorf("reload models of %s: %w", account.ID, failure))
			continue
		}
		changes = append(changes, change)
	}
	return changes, err
}

func (m *ModelLists) refresh(ctx context.Context, account Account) (ModelsChanged, error) {
	change := ModelsChanged{CLI: account.CLI, AccountID: account.ID, Added: []driver.Model{}, Removed: []driver.Model{}}
	use, err := m.installs.Use(account.CLI)
	if err != nil {
		return change, err
	}
	defer use.Done()
	change.Version = use.Version
	id := "models-" + strings.ToLower(rand.Text()[:12])
	session := Session{ID: id, Token: rand.Text(), Account: account, Version: use.Version, ReadOnly: true}
	if account.ForChannels {
		session.Channel = m.environments.Folders.home(true)
	}
	defer func() { _ = m.environments.Remove(id) }()
	env, err := m.environments.Open(session)
	if err != nil {
		return change, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	models, err := driver.ReadModels(ctx, string(account.CLI), env)
	if err != nil {
		return change, err
	}
	if use.Outdated() {
		return change, fmt.Errorf("%s changed while its models were being read", account.CLI)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	before := m.lists[account.ID]
	for _, model := range models {
		if !slices.ContainsFunc(before, func(old driver.Model) bool { return old.ID == model.ID }) {
			change.Added = append(change.Added, model)
		}
	}
	for _, old := range before {
		if !slices.ContainsFunc(models, func(model driver.Model) bool { return old.ID == model.ID }) {
			change.Removed = append(change.Removed, old)
		}
	}
	m.lists[account.ID] = copyModels(models)
	change.Models = copyModels(models)
	return change, nil
}
