package cliagents

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"reflect"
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

	same bool
}

// ModelLists keeps the last good catalogue of each account. Discovery runs in
// that account's environment, using a lease on the selected executable.
type ModelLists struct {
	installs     *Installs
	environments Environments
	mu           sync.Mutex
	lists        map[string][]driver.Model
	read, tried  map[string]time.Time
}

// askTime is how long a CLI may take to answer a question that needs no model.
const askTime = 15 * time.Second

func NewModelLists(installs *Installs, environments Environments) *ModelLists {
	return &ModelLists{installs: installs, environments: environments, lists: map[string][]driver.Model{},
		read: map[string]time.Time{}, tried: map[string]time.Time{}}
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

// due says that a list is a day old, or that there is none yet. After a failure it waits.
func (m *ModelLists) due(account string, every, retry time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Since(m.read[account]) >= every && time.Since(m.tried[account]) >= retry
}

func (m *ModelLists) forget(account string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.lists, account)
	delete(m.read, account)
	delete(m.tried, account)
}

// borrow runs work with an account's CLI, outside of any task. The CLI gets a session for
// that, of which nothing stays.
func borrow(installs *Installs, environments Environments, account Account, purpose string, work func(driver.Environment, *Use) error) (err error) {
	use, err := installs.Use(account.CLI)
	if err != nil {
		return err
	}
	defer use.Done()
	id := purpose + "-" + strings.ToLower(rand.Text()[:12])
	session := Session{ID: id, Token: rand.Text(), Account: account, Version: use.Version, ReadOnly: true}
	if account.ForChannels {
		session.Channel = environments.Folders.home(true)
	}
	defer func() { _ = environments.Remove(id) }()
	env, err := environments.Open(session)
	if err != nil {
		return err
	}
	return work(env, use)
}

func (m *ModelLists) refresh(ctx context.Context, account Account) (ModelsChanged, error) {
	change := ModelsChanged{CLI: account.CLI, AccountID: account.ID, Added: []driver.Model{}, Removed: []driver.Model{}}
	m.mu.Lock()
	m.tried[account.ID] = time.Now()
	m.mu.Unlock()
	var models []driver.Model
	err := borrow(m.installs, m.environments, account, "models", func(env driver.Environment, use *Use) (err error) {
		change.Version = use.Version
		ctx, cancel := context.WithTimeout(ctx, askTime)
		defer cancel()
		models, err = driver.ReadModels(ctx, string(account.CLI), env)
		if err == nil && use.Outdated() {
			err = fmt.Errorf("%s changed while its models were being read", account.CLI)
		}
		return err
	})
	if err != nil {
		return change, err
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
	change.same = reflect.DeepEqual(before, models)
	m.lists[account.ID], m.read[account.ID] = copyModels(models), time.Now()
	change.Models = copyModels(models)
	return change, nil
}
