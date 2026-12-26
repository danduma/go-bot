//go:build sim

package cliagent

import "slices"

// Work names the sessions for which simulated time has to wait: those at work, those with
// news that nobody was told yet, and those that still delete an old conversation.
func (e *Engine) Work() (busy []string) {
	for _, s := range e.list() {
		s.mu.Lock()
		switch {
		case slices.ContainsFunc(s.data.Runs, func(r *run) bool {
			return !r.State.Terminal() && (r.State.Execution != "waiting" || s.data.Background > 0)
		}):
			busy = append(busy, "agent "+s.ref.Handle+" is working")
		case slices.ContainsFunc(s.data.Notices, func(n noticeState) bool { return !n.Accepted }):
			busy = append(busy, "the news of agent "+s.ref.Handle+" is on its way")
		case len(s.data.Dispose) > 0 && !s.data.Forgetting:
			busy = append(busy, "agent "+s.ref.Handle+" deletes an old conversation")
		}
		s.mu.Unlock()
	}
	return busy
}
