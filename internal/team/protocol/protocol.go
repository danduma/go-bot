// Package protocol defines the local Team command wire format without a
// service, runtime or execution engine implementation.
package protocol

import (
	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
)

const BotIDEnvironment = "GO_BOT_ID"

const DefaultSocket = "/root/harness/.dsh/team.sock"

type Request struct {
	Version   int             `json:"version"`
	BotID     string          `json:"botId"`
	Command   string          `json:"command"`
	To        string          `json:"to,omitempty"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	ReplyTo   string          `json:"replyTo,omitempty"`
	Options   []string        `json:"options,omitempty"`
	After     domain.Sequence `json:"after,omitempty"`
	Limit     int             `json:"limit,omitempty"`
	Peek      bool            `json:"peek,omitempty"`
	Wait      bool            `json:"wait,omitempty"`
	TimeoutMS int             `json:"timeoutMs,omitempty"`
}
type Response struct {
	Result any                 `json:"result,omitempty"`
	Error  *enginebridge.Error `json:"error,omitempty"`
}
