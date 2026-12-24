// Command program is the stand-in CLI as a program of its own. It replays the
// recording that CLIFIXTURE_RECORDING names.
package main

import (
	"fmt"
	"os"

	"kami/internal/testsupport/clifixture"
)

func main() {
	fmt.Fprintln(os.Stderr, "set", clifixture.RecordingVariable, "to a recorded conversation")
	os.Exit(clifixture.Mismatch)
}
