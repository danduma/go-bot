//go:build sim

package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"
	"kami/harness/agent"
	"kami/harness/clock"
	"kami/harness/failure"
	"kami/harness/sessiontitle"
	"kami/harness/skills"
	"kami/internal/accountsettings"
	"kami/internal/durablefs"
	"kami/internal/executor"
	"kami/internal/modelsettings"
)

// This build is driven by a program on the same computer, sim/kamisim/host.py.
// It is told where to live, because it runs outside the image and several run
// side by side.
const (
	simData  = "KAMI_SIM_DATA"  // takes the place of the data volume
	simState = "KAMI_SIM_STATE" // what belongs to the simulation and not to the account
	simTime  = "KAMI_SIM_TIME"  // when a new simulation begins
	simPort  = "KAMI_SIM_PORT"  // 0 or nothing for a free one
)

// simulation is the connection between a Host and the program that drives it.
type simulation struct {
	where     place
	clockFile string
	requests  *requestRecord
	failures  *failureList
	model     simModel

	// moving holds one item while time moves or the Host is waited for.
	moving  chan struct{}
	saved   time.Time // what clockFile says; belongs to whoever is moving
	host    atomic.Pointer[driven]
	arrived atomic.Uint64 // requests that can change something
	served  atomic.Uint64

	mu     sync.Mutex
	handed map[string]*handedContext // by chat
}

// openSimulation stops the clock, so it comes before everything that uses one.
func openSimulation() (*simulation, error) {
	data, state := os.Getenv(simData), os.Getenv(simState)
	if !filepath.IsAbs(data) || !filepath.IsAbs(state) {
		return nil, fmt.Errorf("this Host was built for simulations and needs absolute paths in %s and %s", simData, simState)
	}
	port, err := strconv.ParseUint(cmp.Or(os.Getenv(simPort), "0"), 10, 16)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", simPort, err)
	}
	if err := durablefs.EnsureDirectory(state); err != nil {
		return nil, err
	}
	s := &simulation{
		// Whoever drives it can do everything, so nobody else may reach it.
		where:     place{data: data, agentsHome: filepath.Join(data, ".agents"), searchIndex: filepath.Join(state, "session-search.sqlite"), listen: net.JoinHostPort("127.0.0.1", strconv.FormatUint(port, 10))},
		clockFile: filepath.Join(state, "clock"),
		moving:    make(chan struct{}, 1),
		handed:    map[string]*handedContext{},
	}
	now, err := s.beginning()
	if err != nil {
		return nil, err
	}
	if s.requests, err = openRequestRecord(filepath.Join(state, "requests.jsonl")); err != nil {
		return nil, err
	}
	if s.model, err = takeModel(filepath.Join(state, "model.json")); err != nil {
		return nil, err
	}
	if s.failures, err = openFailureList(filepath.Join(state, "failures.json")); err != nil {
		return nil, err
	}
	clock.Start(now)
	sessiontitle.BeforeAnswer.Store(true)
	failed := s.failures.add
	failure.Receiver.Store(&failed)
	uuid.SetRand(new(orderedIDs))
	go stopWithDriver()
	return s, s.saveClock()
}

// stopWithDriver ends the Host when the program that started it is gone, even
// if that was killed: its end of the standard input closes with it.
func stopWithDriver() {
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
}

// beginning is the time that the last run reached. The start time is for the
// first run, but may also skip the time in between.
func (s *simulation) beginning() (time.Time, error) {
	var reached, asked time.Time
	raw, err := os.ReadFile(s.clockFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return asked, err
	}
	if err == nil {
		if reached, err = time.Parse(time.RFC3339Nano, strings.TrimSpace(string(raw))); err != nil {
			return asked, fmt.Errorf("read the simulated time: %w", err)
		}
	}
	if text := os.Getenv(simTime); text != "" {
		if asked, err = time.Parse(time.RFC3339Nano, text); err != nil {
			return asked, fmt.Errorf("%s: %w", simTime, err)
		}
	} else if reached.IsZero() {
		return asked, fmt.Errorf("a new simulation needs its first time in %s", simTime)
	} else {
		return reached, nil
	}
	if asked.Before(reached) {
		return asked, fmt.Errorf("the simulation has reached %s and cannot go back to %s", reached.Format(time.RFC3339), asked.Format(time.RFC3339))
	}
	return asked, nil
}

// saveClock lets a copy of a stopped Host continue at the time it reached. It
// runs at every stop on the way, so it does not wait for the disk: only the
// Host can be killed in between, not the computer.
func (s *simulation) saveClock() error {
	now := clock.Now()
	if now.Equal(s.saved) {
		return nil
	}
	next := s.clockFile + ".next"
	err := os.WriteFile(next, []byte(now.UTC().Format(time.RFC3339Nano)+"\n"), 0o600)
	if err == nil {
		err = os.Rename(next, s.clockFile)
	}
	if err != nil {
		return fmt.Errorf("save the simulated time: %w", err)
	}
	s.saved = now
	return nil
}

func (s *simulation) place() place { return s.where }

// simModel is the one model of a simulation, in the state folder. The driver
// writes the file before every start, and the Host takes it away because the
// key is in it. A route would be too late: what became due while the Host was
// stopped is started before anyone can call it.
type simModel struct {
	URL      string `json:"url"`
	Key      string `json:"key"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Effort   string `json:"effort"`
}

func takeModel(path string) (model simModel, err error) {
	raw, err := os.ReadFile(path)
	if err == nil {
		err = errors.Join(json.Unmarshal(raw, &model), os.Remove(path))
	}
	if err != nil {
		return model, fmt.Errorf("read the model of this simulation: %w", err)
	}
	return model, nil
}

// useModel makes it the model of the account and of every chat. A copy can
// have another one than its original.
func (s *simulation) useModel(ctx context.Context, account *accountsettings.Store) error {
	s.failures.until(ctx)
	return account.ChangeModels(ctx, func(state *modelsettings.Snapshot) error {
		catalog := &state.Catalog
		id := cmp.Or(catalog.DefaultEndpointID, uuid.NewString())
		catalog.DefaultEndpointID = id
		catalog.Endpoints = map[string]modelsettings.Endpoint{id: {
			Name: "sim", BaseURL: s.model.URL, APIKey: s.model.Key, AuthType: modelsettings.APIKeyAuth,
			Protocol: s.model.Protocol, Models: []string{s.model.Name}, ReasoningEffort: s.model.Effort,
		}}
		choice := catalog.Default()
		for chat := range state.Sessions {
			state.Sessions[chat] = choice
		}
		_, err := catalog.Resolve(choice)
		return err
	})
}

// builder does without the image's checks of its Linux container. On a Mac the
// shell and changes to files therefore answer that they need one.
func (s *simulation) builder(string) (executor.Builder, error) {
	return executor.Builder{BrowserRoot: filepath.Join(os.TempDir(), "agent-browser"), Skills: &skills.Registry{DSHHome: filepath.Join(s.where.data, skills.UserDSHHomeDir), AgentsHome: s.where.agentsHome}}, nil
}

// homes are made without the image's Python. openPersistentHomes would tell
// every chat that it is missing, which changes what the model does.
func (s *simulation) homes(_ context.Context, root string) (*persistentHomes, error) {
	h := &persistentHomes{status: map[string]restoreStatus{}}
	for name, home := range map[string]*hostHome{ownerHome: &h.owner, restrictedHome: &h.restricted} {
		home.directory = filepath.Join(root, name)
		if err := durablefs.EnsureDirectory(filepath.Join(home.directory, ".local", "bin")); err != nil {
			return nil, err
		}
		home.environment = executor.HomeEnvironment(home.directory, nil, nil, os.Getenv("PATH"), "")
	}
	return h, nil
}

func (s *simulation) record(transport http.RoundTripper) http.RoundTripper {
	return recordingTransport{s.requests, transport}
}

// handedContext is a text for one turn of one chat.
type handedContext struct {
	name, text string
	// after is the turn that was running when the text came, and turn the one
	// that got it. Both count from one; zero is none.
	after, turn uint64
}

// hand keeps a text for the next turn that starts in the chat.
func (s *simulation) hand(chat, name, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handed[chat] = &handedContext{name: name, text: text, after: s.openTurn(chat)}
}

func (s *simulation) openTurn(chat string) uint64 {
	host := s.host.Load()
	if host == nil {
		return 0
	}
	runtime, live := host.native.Session(chat)
	if !live {
		return 0
	}
	start, open := runtime.OpenTurn()
	if !open {
		return 0
	}
	return start + 1
}

// sections adds the handed text to what Kami itself tells the chat, in every
// step of the one turn it is for.
func (s *simulation) sections(chat string, sections []agent.RuntimeContextSection) []agent.RuntimeContextSection {
	s.mu.Lock()
	defer s.mu.Unlock()
	handed := s.handed[chat]
	if handed == nil {
		return sections
	}
	turn := s.openTurn(chat)
	switch {
	case turn == 0 || turn == handed.after:
		return sections
	case handed.turn == 0:
		handed.turn = turn
	case handed.turn != turn:
		delete(s.handed, chat)
		return sections
	}
	return append(sections, agent.RuntimeContextSection{Name: handed.name, Text: handed.text, Source: "builtin:session-context"})
}
