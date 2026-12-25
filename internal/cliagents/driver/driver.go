// Package driver is the thin layer between Kami and a CLI: start it, send
// messages, stream what happens, interrupt and stop. The CLI does everything else.
package driver

import (
	"context"
	"strings"
	"time"

	"kami/enginebridge"
	"kami/internal/executor"
)

type Driver interface {
	// Open starts the CLI and opens or resumes a session. It does not start a turn.
	Open(ctx context.Context, o Options) (Conn, error)
	// Check runs the opening handshake only. The updater uses it on a new version.
	Check(ctx context.Context, env Environment) error
	Models(ctx context.Context, env Environment) ([]Model, error)
	Quota(ctx context.Context, env Environment) (Quota, error)
}

type Options struct {
	// Process returns what the next process of the session runs from. A session lasts
	// longer than its processes: a driver closes one that has nothing to do, or that is
	// of an old version, and starts the next one with the next message.
	Process func(context.Context) (Lease, error)
	// SessionID is the CLI's own id, empty for a new session. A CLI knows an id only once
	// a message has been applied in it. Opening one that it does not know fails with
	// SessionMissing.
	SessionID     string
	Workspace     string
	Model, Effort string
	Context       string     // standing instructions, used when the session is created
	Tools         ToolServer // Kami's own tools, offered over MCP
}

// Lease is one version of a CLI, for as long as one process runs from it.
type Lease struct {
	Environment Environment
	Outdated    func() bool // another version is in use by now; nil if that cannot happen
	Done        func()      // called once, when the process has ended; may be nil
}

func (l Lease) outdated() bool { return l.Outdated != nil && l.Outdated() }

func (l Lease) done() {
	if l.Done != nil {
		l.Done()
	}
}

// ToolServer is the command that serves Kami's tools to the CLI.
type ToolServer struct {
	Command   string
	Arguments []string
	Variables []string
}

// Environment is everything a CLI runs with. cliagents.Environments makes it, so
// that no driver decides what its CLI may see.
type Environment struct {
	Binary    string
	Arguments []string // before those of the driver
	Variables []string // all of them; nothing is inherited from the Host
	Private   string   // the account's own folder
	Files     string   // where Kami puts files for the session, and the CLI may write
	Tools     string   // where Kami puts files the CLI may only read, such as MCP settings
	Access    executor.Access
	Programs  Programs
}

// Variable returns the value of one variable.
func (e Environment) Variable(name string) string {
	for _, entry := range e.Variables {
		if value, found := strings.CutPrefix(entry, name+"="); found {
			return value
		}
	}
	return ""
}

// Programs starts a program within bounds. In the Host this is executor.Builder.
type Programs interface {
	Program(access executor.Access, environment []string, path string, arguments ...string) (*executor.Program, error)
}

// Conn is one open session. Each driver reads its process in its own goroutine into an
// Events queue, so a slow session never blocks the CLI. One goroutine per session calls
// Conn, reads Events and writes the journal.
//
// Send and Steer return once the message is written, and then its fate arrives as one
// event: Applied or Refused. If they return an error, the message was not sent and there
// is no event. Only when Exited comes without either is the fate unknown; History knows.
type Conn interface {
	SessionID() string
	Send(ctx context.Context, m Message) error  // starts a turn
	Steer(ctx context.Context, m Message) error // joins the running turn
	// Interrupt ends the running turn, and nothing that was sent before goes on after
	// it: messages that are not in the conversation yet are refused with the outcome
	// Cancelled. It returns once it is written; the end of the turn arrives as an event.
	Interrupt(ctx context.Context) error
	History(ctx context.Context) ([]Turn, error) // what the CLI itself recorded; used by recovery
	// Events must be read until it is closed, also after Close.
	Events() <-chan Event
	// Close interrupts the turn and stops everything that the session started.
	Close() error
}

// Message has a UUID as its ID; drivers map it to the CLI's own format.
type Message struct {
	ID, Text      string
	Images, Files []string
}

type Turn struct {
	ID       string
	Messages []HistoryMessage
	Final    string
	Outcome  Outcome
}

// HistoryMessage has no ID from agy; match its text, which contains Kami's
// message reference.
type HistoryMessage struct {
	ID, Text string
	Queued   bool
}

type Kind string

const (
	SessionOpened Kind = "session" // Text is the CLI's id of the session, which can change until a message is applied
	Applied       Kind = "applied" // the message is now in the conversation
	// Refused means that the message is not in the conversation and will not be. If the CLI
	// died before it had recorded a message that it was already working on, the event has
	// the turn's id: tools may have run, so think before sending the message again.
	Refused      Kind = "refused"
	Text         Kind = "text"    // a piece of a message that is being written
	Said         Kind = "message" // a whole message
	Reasoning    Kind = "reasoning"
	ToolStarted  Kind = "tool.started"
	ToolEnded    Kind = "tool.ended"
	Background   Kind = "background"
	UsageChanged Kind = "usage"
	QuotaChanged Kind = "quota"
	Notice       Kind = "notice" // the CLI goes on, but people may want to know: it tries again, or uses another model
	TurnStarted  Kind = "turn.started"
	TurnEnded    Kind = "turn.ended"
	Exited       Kind = "exited" // always the last event
)

type Outcome string

const (
	Completed Outcome = "completed"
	Cancelled Outcome = "cancelled"
	Failed    Outcome = "failed"
)

type Event struct {
	Kind   Kind
	TurnID string // on every turn event; an event for an older turn never ends the current one
	// MessageID is Kami's id on applied and refused. On text and message it is the CLI's
	// id of the answer, whose parts belong together.
	MessageID   string
	ToolID      string // tells calls apart that run at the same time
	Text, Label string
	// Whole is all that the conversation keeps of a tool call or its result. It begins with
	// the text that Text can have the start of, and is empty if there is no more than Text.
	// It is for finding things in Kami's record, not for showing.
	Whole   string  `json:",omitempty"`
	Running int     // background: commands that still run after their turn
	Outcome Outcome // of a turn, a tool call, or a message that an interrupt withdrew
	Failure *enginebridge.Error
	Usage   *Usage
	Quota   *Quota
}

type Usage struct{ Input, CachedInput, Output, Context int64 }

type Model struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Efforts     []string `json:"efforts,omitempty"`
	Default     bool     `json:"default,omitempty"`
}

// Window is a limit on use, such as "5h", "weekly" or "weekly opus".
type Window struct {
	Name        string    `json:"name"`
	UsedPercent float64   `json:"usedPercent"`
	ResetsAt    time.Time `json:"resetsAt,omitzero"`
	// Partial is a limit for a single kind of model. A full one does not block the account.
	// Claude and Codex set it, the CLIs that tell of limits during a run.
	Partial bool `json:"-"`
}

type Quota struct {
	Known     bool      `json:"known"` // false for one that pays for what it uses
	Plan      string    `json:"plan,omitempty"`
	Windows   []Window  `json:"windows,omitempty"`
	Blocked   bool      `json:"blocked"`
	CheckedAt time.Time `json:"checkedAt,omitzero"`
}
