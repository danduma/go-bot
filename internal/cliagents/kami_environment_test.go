package cliagents

import (
	"path/filepath"
	"testing"

	"kami/internal/cliagents/driver"
)

func TestWorkerSessionIdentitySurvivesEnvironmentFiltering(t *testing.T) {
	for _, spec := range Specs() {
		for _, shared := range []bool{false, true} {
			t.Run(string(spec.ID)+map[bool]string{false: "/owner", true: "/channel"}[shared], func(t *testing.T) {
				e, root := environments(t)
				s := ownerSession(root, NewAccount(spec.ID, "one", SignedIn))
				s.Token = "random-session-identity"
				s.Variables = []string{driver.SessionVariable + "=forged"}
				if shared {
					s.Account.ForChannels = true
					s.Channel = filepath.Join(root, "workspaces", "channels", "c1")
					s.Workspace = filepath.Join(s.Channel, "job")
				}
				if shared && spec.Terminals {
					if _, err := e.Open(s); err == nil {
						t.Fatal("terminal-based CLI unexpectedly accepted a channel task")
					}
					return
				}
				env := open(t, e, s)
				if got := env.Variable(driver.SessionVariable); got != s.Token {
					t.Fatalf("worker identity = %q, want %q", got, s.Token)
				}
			})
		}
	}
}
