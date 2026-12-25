package cliagents

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"kami/harness/clock"
	"kami/internal/durablefs"
	"kami/internal/localstate"
)

// Source tells where an account's login comes from.
type Source string

const (
	SignedIn     Source = "signed-in"
	KamiSettings Source = "kami-settings" // the API keys saved in Kami's model settings
)

// Account is one login of one CLI. The login itself stays in the CLI's own files.
type Account struct {
	ID      string `json:"id"`
	CLI     CLI    `json:"cli"`
	Name    string `json:"name"`
	Note    string `json:"note,omitempty"` // when to use it
	Enabled bool   `json:"enabled"`
	Source  Source `json:"source"`
	// ForChannels marks an account for tasks that other people can start. A CLI
	// can read and change everything in its account's folder: the login, all
	// earlier conversations, and settings that run commands. So an account works
	// either for the owner's tasks or for those, never for both.
	ForChannels bool      `json:"forChannels,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	Login       *Login    `json:"login,omitempty"` // nil until somebody has signed in

	unknown unknownFields
}

// Login says who signed in, without the login itself.
type Login struct {
	Name string    `json:"name,omitempty"` // an email address or the like, for the owner
	Plan string    `json:"plan,omitempty"`
	At   time.Time `json:"at"`
	Out  bool      `json:"out,omitempty"` // signed out since then
	// Keys tell whether two accounts have the same login. They are digests, by the service
	// that a login is for: OpenCode can have several, and the others have one under "". A
	// login is left out if the CLI does not say enough.
	Keys map[string]string `json:"keys,omitempty"`
}

// shares tells whether both have the same login for some service.
func (l Login) shares(other Login) bool {
	for service, key := range l.Keys {
		if other.Keys[service] == key {
			return true
		}
	}
	return false
}

// SignedIn is about what the owner did. The vendor can have ended the login since.
func (a Account) SignedIn() bool { return a.Login != nil && !a.Login.Out }

// Installed tells which versions of a CLI Kami uses.
type Installed struct {
	Version  string `json:"version,omitempty"`
	Previous string `json:"previous,omitempty"`
	// Worked is the version that last completed a run, which is more than a check can
	// tell. It stays on disk until a newer one has completed one too.
	Worked string   `json:"worked,omitempty"`
	Held   []string `json:"held,omitempty"` // versions that did not work
	Trial  *Trial   `json:"trial,omitempty"`

	unknown unknownFields
}

// Trial is about a version that is being tried or did not pass for sure. It is saved
// first, because a broken version could end the Host, which would then try it again at
// every start.
type Trial struct {
	Version  string     `json:"version"`
	Failures int        `json:"failures"`
	Begun    *time.Time `json:"begun,omitempty"` // still set if the Host ended during the trial
}

// State is the content of agents.json. The order of Accounts is the owner's.
type State struct {
	Accounts  []Account         `json:"accounts"`
	Installed map[CLI]Installed `json:"installed"`

	unknown unknownFields
}

// Account returns the account with this id.
func (s *State) Account(id string) (Account, bool) {
	index := slices.IndexFunc(s.Accounts, func(a Account) bool { return a.ID == id })
	if index < 0 {
		return Account{}, false
	}
	return s.Accounts[index], true
}

var ErrNoAccount = errors.New("there is no such agent account")

var identifier = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// NewAccount returns an enabled account with a random id. The id names folders
// and appears in logs, so it says nothing about the person.
func NewAccount(cli CLI, name string, source Source) Account {
	return Account{ID: strings.ToLower(rand.Text()[:10]), CLI: cli, Name: name, Enabled: true, Source: source, CreatedAt: clock.Now().UTC()}
}

// add puts a new account behind the others with a subscription, and before those that cost
// money for each use. The owner can change the order.
func (s *State) add(account Account) {
	at := len(s.Accounts)
	if account.Source == SignedIn {
		if first := slices.IndexFunc(s.Accounts, func(a Account) bool { return a.Source == KamiSettings }); first >= 0 {
			at = first
		}
	}
	s.Accounts = slices.Insert(s.Accounts, at, account)
}

// change edits one account, and fails if it is not there any more.
func (s *State) change(id string, edit func(*Account)) error {
	index := slices.IndexFunc(s.Accounts, func(a Account) bool { return a.ID == id })
	if index < 0 {
		return ErrNoAccount
	}
	edit(&s.Accounts[index])
	return nil
}

func (s *State) check() error {
	seen := map[string]bool{}
	for _, account := range s.Accounts {
		if !identifier.MatchString(account.ID) || seen[account.ID] {
			return fmt.Errorf("agent account id %q is invalid or used twice", account.ID)
		}
		seen[account.ID] = true
		if _, err := SpecOf(account.CLI); err != nil {
			return err
		}
		if account.Source != SignedIn && account.Source != KamiSettings {
			return fmt.Errorf("agent account %s has an unknown source %q", account.ID, account.Source)
		}
	}
	return nil
}

// Store keeps State in one file. Every change is read, made and written under a
// lock that also holds between processes, so no writer loses another's change.
type Store struct {
	path string
	mu   sync.Mutex
}

func OpenStore(path string) (*Store, error) {
	if err := durablefs.EnsureDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	store := &Store{path: path}
	_, err := store.Read()
	return store, err
}

// Read returns the saved state. It needs no lock, because the file is replaced
// as a whole.
func (s *Store) Read() (State, error) {
	state := State{Installed: map[CLI]Installed{}}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("read %s: %w", filepath.Base(s.path), err)
	}
	if state.Installed == nil {
		state.Installed = map[CLI]Installed{}
	}
	return state, state.check()
}

// Update changes the saved state. If change fails, nothing is written.
func (s *Store) Update(change func(*State) error) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, err := lockFile(context.Background(), s.path+".lock")
	if err != nil {
		return State{}, err
	}
	defer unlock()
	state, err := s.Read()
	if err != nil {
		return state, err
	}
	if err := errors.Join(change(&state), state.check()); err != nil {
		return State{}, err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return State{}, err
	}
	return state, localstate.WritePrivate(s.path, append(data, '\n'))
}

// lockFile waits until no other process, and nobody else in this one, has the lock.
// It ends with its holder, so a crash leaves none behind.
func lockFile(ctx context.Context, path string) (unlock func(), err error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	for wait := time.Millisecond; ; wait = min(2*wait, 100*time.Millisecond) {
		err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { _ = lock.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
			return nil, errors.Join(err, lock.Close())
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), lock.Close())
		case <-time.After(wait):
		}
	}
}

// unknownFields keeps what a newer Kami wrote, so that going back to an older
// one for a while loses nothing.
type unknownFields map[string]json.RawMessage

func decodeKeeping(data []byte, known any) (unknownFields, error) {
	if err := json.Unmarshal(data, known); err != nil {
		return nil, err
	}
	var all unknownFields
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	kind := reflect.TypeOf(known).Elem()
	for index := range kind.NumField() {
		name, _, _ := strings.Cut(kind.Field(index).Tag.Get("json"), ",")
		delete(all, name)
	}
	return all, nil
}

func encodeKeeping(unknown unknownFields, known any) ([]byte, error) {
	data, err := json.Marshal(known)
	if err != nil || len(unknown) == 0 {
		return data, err
	}
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	for name, value := range unknown {
		if _, taken := all[name]; !taken {
			all[name] = value
		}
	}
	return json.Marshal(all)
}

// The plain types have the same fields without these methods, which would
// otherwise call themselves.
type (
	plainState     State
	plainAccount   Account
	plainInstalled Installed
)

func (s *State) UnmarshalJSON(data []byte) (err error) {
	s.unknown, err = decodeKeeping(data, (*plainState)(s))
	return err
}
func (s State) MarshalJSON() ([]byte, error) { return encodeKeeping(s.unknown, plainState(s)) }

func (a *Account) UnmarshalJSON(data []byte) (err error) {
	a.unknown, err = decodeKeeping(data, (*plainAccount)(a))
	return err
}
func (a Account) MarshalJSON() ([]byte, error) { return encodeKeeping(a.unknown, plainAccount(a)) }

func (i *Installed) UnmarshalJSON(data []byte) (err error) {
	i.unknown, err = decodeKeeping(data, (*plainInstalled)(i))
	return err
}
func (i Installed) MarshalJSON() ([]byte, error) {
	return encodeKeeping(i.unknown, plainInstalled(i))
}
