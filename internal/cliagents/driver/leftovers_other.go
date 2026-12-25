//go:build !linux

package driver

import "os"

// The Host runs on Linux. Elsewhere only tests start a CLI, and stopping its
// process group is enough for them.
func descendants(int) []*os.Process { return nil }

func stopSession(string, []int, []*os.Process) error { return nil }
