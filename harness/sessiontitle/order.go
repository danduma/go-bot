//go:build !sim

package sessiontitle

// beforeAnswer lets the turn go on: nobody waits for a title.
func beforeAnswer(<-chan struct{}) {}
