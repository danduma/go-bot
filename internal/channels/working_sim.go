//go:build sim

package channels

// Working reports whether a channel is being answered. An answer that waits for
// the owner counts as well: only the channel's own goroutine can tell.
func (s *Service) Working() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.workers) > 0
}
