package host

import (
	"os"
	"testing"

	"kami/internal/executor"
)

// The image's own Node, Chromium and SDK check builds within the limits of a job.
func TestTheImageChecksBuildsWhileConfined(t *testing.T) {
	builder, err := executor.NewVerifiedBuilder("container")
	if err != nil {
		t.Skip("needs the Host image: " + err.Error())
	}
	for _, path := range []string{"/usr/local/bin/node", "/usr/share/kami/apps/sdk/document.ts", hostBrowser()} {
		if _, err := os.Stat(path); err != nil {
			t.Skip("needs the Host image: " + err.Error())
		}
	}
	root := shortFolder(t, "/root")
	t.Setenv("TMPDIR", root)
	tool, store := checkedAppTool(t, root, appCheck{node: "/usr/local/bin/node", sdk: "/usr/share/kami/apps/sdk", browser: hostBrowser(), programs: builder})
	brokenChangeStaysOut(t, tool, store)
}
