package cliagent

import (
	"time"

	"kami/harness/clock"
)

// A parent must hear a question even while the driver is opening or sending.
// One notifier per session preserves journal order without holding the session
// lock across Host callbacks, which can answer the question immediately.
func (s *session) noticeLoop() {
	defer close(s.noticeDone)
	retry := clock.NewTimer(time.Minute)
	defer retry.Stop()
	for {
		s.mu.Lock()
		s.notify()
		s.mu.Unlock()
		select {
		case <-s.life.Done():
			return
		case <-s.noticeWake:
		case <-retry.C:
			retry.Reset(time.Minute)
		}
	}
}
