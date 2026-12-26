package host

import (
	"testing"

	"kami/internal/accountsettings"
	"kami/internal/apps"
)

func TestOnlyJobsOfMarketAppsAreOffline(t *testing.T) {
	programs := &openPrograms{}
	f := newAppJobsFixture(t, shortFolder(t, ""), programs)
	market, own, earlier := f.install(`{}`), f.own(), f.own()
	// This one is known as installed only from the account settings.
	if err := f.account.Update(t.Context(), func(d *accountsettings.Data) error {
		d.Apps = map[string]accountsettings.AppInstallation{"older": {AppID: earlier.ID}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		app     apps.App
		offline bool
	}{{market, true}, {own, false}, {earlier, true}} {
		folder := t.TempDir()
		// Node only prints its version, because the limits are what matters here.
		job := apps.JobProcess{App: test.app.ID, Name: "refresh", Folder: folder, Script: "--version", Runtime: folder + "/runtime.mjs",
			Temporary: t.TempDir(), Session: "synthetic-session", Socket: f.host.socket()}
		if err := f.host.run(t.Context(), job); err != nil {
			t.Fatal(err)
		}
		if got := programs.access[len(programs.access)-1]; got.Offline != test.offline {
			t.Errorf("%s: offline is %v", test.app.Title, got.Offline)
		}
	}
}
