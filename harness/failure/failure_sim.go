//go:build sim

package failure

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
)

// Receiver gets the text of every reported failure.
var Receiver atomic.Pointer[func(string)]

// Report tells that the described work has failed for good, so whoever tries
// again reports only its last attempt. A nil error is no failure, and neither
// is work whose context was canceled: the owner or a stop ended it. A deadline
// is one, because nobody wanted the work to end there.
func Report(ctx context.Context, err error, work string, args ...any) {
	stopped := ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) && !errors.Is(context.Cause(ctx), context.DeadlineExceeded)
	receive := Receiver.Load()
	if err == nil || stopped || receive == nil {
		return
	}
	(*receive)(fmt.Sprintf(work, args...) + " failed: " + err.Error())
}
