//go:build !sim

package connectors

import (
	"context"
	"time"

	"kami/thirdparty/accounts"
)

// fetchers is how many items of one source are read at once.
const fetchers = 4

// pause is the time until the next sync.
func (s *Service) pause() time.Duration { return s.options.Every }

// refused hears of changes that Kami wanted to make and may not. Only a
// simulation keeps them; see asof_sim.go.
func (*Service) refused(context.Context, Connection, apiArgs, accounts.Request) {}

func (*Service) syncAtArrival() bool { return false }
