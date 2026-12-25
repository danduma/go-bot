//go:build !linux

package executor

// Only Linux can confine a program, so there is none on trial.
type supervisor struct{}

func (*supervisor) discard()         {}
func (*supervisor) watch() error     { return nil }
func (*supervisor) exceeded() string { return "" }

func (Access) CleanSharedMemory() error { return nil }
