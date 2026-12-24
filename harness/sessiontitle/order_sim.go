//go:build sim

package sessiontitle

import "sync/atomic"

// BeforeAnswer finishes each title before its turn asks its own question.
// Otherwise chance decides which of the two is first in the journal, and the
// same message would not lead to the same journal.
var BeforeAnswer atomic.Bool

func beforeAnswer(titled <-chan struct{}) {
	if BeforeAnswer.Load() {
		<-titled
	}
}
