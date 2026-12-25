package apps

import (
	"os/exec"
	"strings"
	"testing"
)

func TestSubscribeFollowsTheClientWithoutPolling(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("needs Node")
	}
	command := exec.CommandContext(t.Context(), node, "testdata/subscribe.mjs")
	command.Stdin = strings.NewReader(bridgeJS)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
