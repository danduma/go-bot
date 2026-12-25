package host

import (
	"context"

	"kami/internal/engineadapters/cliagent"
)

// cliCopies forgets in the CLI tasks. It is made for one request: the engine cuts its
// record of each task with the match that the tasks were found with.
type cliCopies struct {
	engine *cliagent.Engine
	match  func(string) bool
}

var _ cliForgetter = (*cliCopies)(nil)

func (c *cliCopies) MatchSessions(ctx context.Context, match func(text string) bool) ([]string, error) {
	c.match = match
	return c.engine.MatchSessions(ctx, match)
}

func (c *cliCopies) ForgetSessions(ctx context.Context, handles []string) (removed, pending []string, err error) {
	if len(handles) == 0 || c.match == nil {
		return nil, nil, nil
	}
	return c.engine.ForgetSessions(ctx, handles, c.match)
}
