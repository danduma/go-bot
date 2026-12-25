// Package channels connects Kami to group and private chats on other services.
// Each chat has its own durable agent session, its own instructions from the
// account owner and its own, narrow set of tools.
package channels

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"kami/enginebridge"
)

const (
	Telegram = "telegram"
	Slack    = "slack"
	Discord  = "discord"

	// A new group is pending until the owner says what Kami should do there.
	Pending = "pending"
	Active  = "active"
	Muted   = "muted"

	// Mentions answers everyone who addresses Kami. All lets it read every
	// message and decide. OwnerOnly answers nobody except the owner.
	Mentions  = "mentions"
	All       = "all"
	OwnerOnly = "owner"

	private = "private"
	group   = "group"

	roleOwner  = "owner"
	roleMember = "member"
	roleBot    = "bot"
	roleSelf   = "self"
)

var (
	ErrNotFound = errors.New("channel_not_found")
	ErrInvalid  = errors.New("invalid_channel_request")
)

// Connection is one bot account on one service.
type Connection struct {
	ID      string `json:"id"`
	Service string `json:"service"`
	// Name and Persona are what this bot is called and how it behaves everywhere.
	Name    string `json:"name"`
	Persona string `json:"persona"`
	Enabled bool   `json:"enabled"`
	// Guests lets people other than the owner write to it privately.
	Guests    bool   `json:"guests"`
	OwnerID   string `json:"ownerId,omitempty"`
	OwnerName string `json:"ownerName,omitempty"`
	// PairCode proves that a chat account belongs to the owner.
	PairCode  string    `json:"pairCode,omitempty"`
	CreatedAt time.Time `json:"createdAt"`

	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
	Username string `json:"username,omitempty"`
	Warning  string `json:"warning,omitempty"`
}

// Grants widen what a channel's agent may use. The owner's own private chat
// always has everything, and every other chat starts with nothing.
type Grants struct {
	Memory     bool     `json:"memory"`
	Computer   bool     `json:"computer"`
	Connectors []string `json:"connectors"`
}

type Channel struct {
	ID           string `json:"id"`
	ConnectionID string `json:"connectionId"`
	Chat         string `json:"chat"`
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	// About is what the members of the chat wrote about it there.
	About string `json:"about,omitempty"`
	// Topic is the slug of the owner's topic it belongs to. It is a label for
	// the owner and opens nothing: what the agent may use is in Grants.
	Topic  string `json:"topic,omitempty"`
	Owner  bool   `json:"owner,omitempty"`
	Status string `json:"status"`
	// Left tells a mute because Kami was removed from one the owner chose.
	Left         bool      `json:"left,omitempty"`
	Instructions string    `json:"instructions"`
	Reply        string    `json:"reply"`
	Grants       Grants    `json:"grants"`
	AskedAt      time.Time `json:"askedAt,omitzero"`
	CreatedAt    time.Time `json:"createdAt"`
	LastAt       time.Time `json:"lastAt,omitzero"`

	session *enginebridge.SessionRef
	run     *run
	// reset starts a new session when the current run has ended.
	reset bool
	// greeted records that people were told the owner has been asked.
	greeted bool
}

// run is the input an agent is working on. A run without a Ref was interrupted
// while it was being handed over, so nobody knows whether it was accepted.
type run struct {
	Ref     *enginebridge.RunRef `json:"ref,omitempty"`
	Thread  string               `json:"thread,omitempty"`
	ReplyTo string               `json:"replyTo,omitempty"`
	// Owner is true when only the owner's messages started this run.
	Owner bool     `json:"owner,omitempty"`
	Asked []string `json:"asked,omitempty"`
}

// Message is one stored chat message, in either direction.
type Message struct {
	Seq        int64                      `json:"seq"`
	ID         string                     `json:"id"`
	External   string                     `json:"-"`
	Thread     string                     `json:"thread,omitempty"`
	SenderID   string                     `json:"senderId,omitempty"`
	SenderName string                     `json:"senderName"`
	Role       string                     `json:"role"`
	Text       string                     `json:"text"`
	Files      []enginebridge.ResourceRef `json:"files,omitempty"`
	At         time.Time                  `json:"at"`

	replyThread string
	addressed   bool
}

type outgoing struct {
	seq      int64
	id       string
	channel  string
	Thread   string   `json:"thread,omitempty"`
	ReplyTo  string   `json:"replyTo,omitempty"`
	Text     string   `json:"text,omitempty"`
	Path     string   `json:"path,omitempty"`
	FileName string   `json:"fileName,omitempty"`
	Choices  []string `json:"choices,omitempty"`
	Asks     *asks    `json:"asks,omitempty"`
	// Notice is a message from this service, which the agent has not seen.
	Notice bool `json:"notice,omitempty"`
}

// asks links a delivered question to the run that waits for its answer.
type asks struct {
	Channel     string `json:"channel"`
	Interaction string `json:"interaction"`
	Questions   []ask  `json:"questions"`
}
type ask struct {
	ID       string   `json:"id"`
	Options  []string `json:"options,omitempty"`
	Multiple bool     `json:"multiple,omitempty"`
}

// The types below are the contract with one chat service.

type Identity struct {
	ID, Username, Workspace string
	// Warning describes a setting that would make messages go missing.
	Warning string
}

type Person struct {
	ID, Name string
	Bot      bool
}

type Chat struct {
	ID, Name, Topic string
	Private         bool
}

type File struct {
	Name, MediaType string
	Size            int64
	Fetch           func(context.Context) ([]byte, error)
}

// Incoming is one message, or the news that the bot joined a chat.
type Incoming struct {
	ID     string
	Chat   Chat
	Thread string
	// ReplyThread is where an answer belongs when that differs from Thread.
	ReplyThread string
	From        Person
	At          time.Time
	Text        string
	ToMe        bool
	ReplyTo     string
	// Quote is the message that this one replies to, when the service sends it.
	QuoteName, Quote string
	Files            []File
	// Choice is the index of a pressed button on the message ReplyTo.
	Choice *int
	Joined bool
	Left   bool
	// MovedTo is the new identifier of this chat.
	MovedTo string
}

type Outgoing struct {
	Chat, Thread, ReplyTo, Text string
	Choices                     []string
	FileName                    string
	File                        []byte
	// Key identifies this message, for services that can drop a repeated one.
	Key string
}

type Limits struct {
	Text int // UTF-16 code units in one message.
	File int64
	// Threads says that a thread is one conversation, so follow-ups in a thread
	// where Kami already spoke are addressed to it.
	Threads bool
	// Everywhere says that the bot sees chats nobody invited it to, so only a
	// message to it makes a chat known.
	Everywhere bool
	// Style tells the agent how its text is shown.
	Style string
}

// Adapter speaks one service's protocol. It never decides who may talk to Kami.
type Adapter interface {
	Limits() Limits
	Connect(context.Context) (Identity, error)
	// Run delivers messages until ctx ends or the connection is lost. It
	// confirms a message to the service only after the sink has stored it.
	Run(context.Context, Sink) error
	Send(context.Context, Outgoing) (string, error)
	Typing(ctx context.Context, chat, thread string)
}

type Sink interface {
	Receive(context.Context, Incoming) error
	// Chats lists the known chats and the last message received from each, so
	// an adapter can fetch what it missed while it was offline.
	Chats() (map[string]string, error)
	Cursor(key string) (string, error)
	SetCursor(key, value string) error
}

// Failure is a rejected request. Permanent means that repeating it is useless.
// Account means that the bot's credentials or setup need the owner.
type Failure struct {
	Message    string
	Permanent  bool
	Account    bool
	RetryAfter time.Duration
}

func (f *Failure) Error() string { return f.Message }

func marshal(v any) string { b, _ := json.Marshal(v); return string(b) }
