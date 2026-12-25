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
