package driver

import (
	"context"
	"time"
)

// OpenClaude is Claude.Open with other times.
func OpenClaude(ctx context.Context, o Options, rest, settling time.Duration) (Conn, error) {
	s, err := openClaude(ctx, o, claudeTimes{rest: rest, settling: settling})
	if err != nil {
		return nil, err
	}
	return s, nil
}

var ClaudeMessage = claudeMessage

// OpenCodex and OpenACP are Codex.Open and ACP.Open with another time of rest.
var (
	OpenCodex = openCodex
	OpenACP   = openACP
)

// WaitForOpenCode sets how long OpenCode may take to load its services.
func WaitForOpenCode(limit time.Duration) (reset func()) {
	before := openCodeLoads
	openCodeLoads = limit
	return func() { openCodeLoads = before }
}
