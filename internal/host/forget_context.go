package host

import (
	"slices"
	"sync"

	"kami/harness/agent"
	"kami/harness/memory"
)

// contextCuts take what is forgotten during a background run out of the context that
// was collected when it started, since each of its steps reads that again.
type contextCuts struct {
	mu      sync.Mutex
	phrases []memory.Phrases // of this run only, and never saved
}

func (c *contextCuts) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.phrases = nil
}

func (c *contextCuts) add(phrases memory.Phrases) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.phrases = append(c.phrases, phrases)
}

func (c *contextCuts) apply(sections []agent.RuntimeContextSection) []agent.RuntimeContextSection {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.phrases) == 0 {
		return sections
	}
	sections = slices.Clone(sections)
	for i := range sections {
		for _, phrases := range c.phrases {
			sections[i].Text, _ = phrases.Cut(sections[i].Text)
		}
	}
	return sections
}
