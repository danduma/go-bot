package host

import (
	"context"
	"crypto/rand"
	"os"

	"kami/internal/apps"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/executor"
)

// appCheck opens a new build of an app in the image's Chromium before it is published.
// The page is code that a worker or somebody on the market wrote, so the browser runs
// within the limits of a job: it sees the system's files and its own temporary folder.
type appCheck struct {
	private  string // The Host's own folder, closed to it.
	node     string
	sdk      string // build/apps/sdk, as the image has it.
	browser  string
	programs driver.Programs
}

// hostBrowser is the Chromium that the image names for everything that needs one.
func hostBrowser() string {
	if path := os.Getenv("AGENT_BROWSER_EXECUTABLE_PATH"); path != "" {
		return path
	}
	return "/usr/bin/chromium"
}

func (c appCheck) look(ctx context.Context, look apps.LookProcess) ([]byte, error) {
	session := rand.Text()
	var printed []byte
	err := runForApp(ctx, driver.Environment{
		Binary: c.node, Private: look.Temporary, Files: look.Temporary, Programs: c.programs,
		Variables: []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + look.Temporary, "TMPDIR=" + look.Temporary, "LANG=C.UTF-8",
			"KAMI_APP=" + look.App, driver.SessionVariable + "=" + session},
		Access: executor.Access{Own: []string{look.Temporary}, Hidden: []string{c.private}, Groups: cliagents.Groups(session)},
	}, look.Temporary, func(line []byte) { printed = line }, look.Script, look.Address, c.sdk, c.browser)
	return printed, err
}
