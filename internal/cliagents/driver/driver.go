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
	Environment   Environment
	SessionID     string // the CLI's own id; empty for a new session
	Workspace     string
	Model, Effort string
	Context       string     // standing instructions, used when the session is created
	Tools         ToolServer // Kami's own tools, offered over MCP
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

// Conn is one open session. Send and Steer return once the message is written;
// proof and refusals arrive as events. Each driver reads its process in its own
// goroutine into an Events queue, so a slow session never blocks the CLI. One
// goroutine per session calls Conn, reads Events and writes the journal.
type Conn interface {
	SessionID() string
	Send(ctx context.Context, m Message) error  // starts a turn
	Steer(ctx context.Context, m Message) error // joins the running turn
	Interrupt(ctx context.Context) error
	History(ctx context.Context) ([]Turn, error) // what the CLI itself recorded; used by recovery
	Events() <-chan Event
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
	SessionOpened Kind = "session"
	Applied       Kind = "applied" // the message is now in the conversation
	Refused       Kind = "refused" // the message did not and will not arrive
	Text          Kind = "text"    // a piece of a message that is being written
	Said          Kind = "message" // a whole message
	Reasoning     Kind = "reasoning"
	ToolStarted   Kind = "tool.started"
	ToolEnded     Kind = "tool.ended"
	Background    Kind = "background"
	UsageChanged  Kind = "usage"
	QuotaChanged  Kind = "quota"
	TurnStarted   Kind = "turn.started"
	TurnEnded     Kind = "turn.ended"
	Exited        Kind = "exited" // always the last event
)

type Outcome string

const (
	Completed Outcome = "completed"
	Cancelled Outcome = "cancelled"
	Failed    Outcome = "failed"
)

type Event struct {
	Kind        Kind
	TurnID      string // on every turn event; an event for an older turn never ends the current one
	MessageID   string
	Text, Label string
	Running     int // background: commands that still run after their turn
	Outcome     Outcome
	Failure     *enginebridge.Error
	Usage       *Usage
	Quota       *Quota
}

type Usage struct{ Input, CachedInput, Output, Context int64 }

type Model struct {
	ID, Name, Description string
	Efforts               []string
	Default               bool
}

// Window is a limit on use, such as "5h", "weekly" or "weekly opus".
type Window struct {
	Name        string
	UsedPercent float64
	ResetsAt    time.Time
}

type Quota struct {
	Known     bool
	Plan      string
	Windows   []Window
	Blocked   bool
	CheckedAt time.Time
}
