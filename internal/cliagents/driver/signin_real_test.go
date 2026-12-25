package driver_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// TestRealSignInsThatEndEarly begins to sign in with the real programs and stops, once in
// the middle and once with a wrong code. The logins in the folders are invented, and no
// account is used or changed. It needs the network, for the links:
//
//	KAMI_REAL_SIGN_INS=codex=/path/codex,claude=/path/claude,agy=/path/agy,opencode=/path/opencode
func TestRealSignInsThatEndEarly(t *testing.T) {
	programs := os.Getenv("KAMI_REAL_SIGN_INS")
	if programs == "" {
		t.Skip("KAMI_REAL_SIGN_INS names no programs")
	}
	const token = `{"token":{"access_token":"invented","refresh_token":"invented","expiry":"2099-01-01T00:00:00Z"}}`
	logins := map[string]map[string]string{
		"codex":  {"auth.json": `{"auth_mode":"apikey","OPENAI_API_KEY":"invented"}`},
		"claude": {".credentials.json": `{"claudeAiOauth":{"accessToken":"invented","refreshToken":"invented","expiresAt":4102444800000,"scopes":["user:inference"],"subscriptionType":"max"}}`},
		"agy":    {".gemini/antigravity-cli/antigravity-oauth-token": token},
	}
	for entry := range strings.SplitSeq(programs, ",") {
		cli, program, _ := strings.Cut(entry, "=")
		t.Run(cli, func(t *testing.T) {
			t.Parallel()
			folder := t.TempDir()
			env := driver.Environment{Binary: program, Private: folder, Files: t.TempDir(), Programs: clifixture.Unconfined{}, Variables: []string{
				"PATH=" + filepath.Dir(program) + ":/usr/bin:/bin", "HOME=" + folder, "TMPDIR=" + t.TempDir(), "CODEX_HOME=" + folder, "CLAUDE_CONFIG_DIR=" + folder,
				"XDG_CONFIG_HOME=" + folder + "/.config", "XDG_DATA_HOME=" + folder + "/.local/share", "XDG_STATE_HOME=" + folder + "/.local/state", "XDG_CACHE_HOME=" + folder + "/.cache",
				"DISABLE_AUTOUPDATER=1", "AGY_CLI_DISABLE_AUTO_UPDATE=1", "OPENCODE_DISABLE_AUTOUPDATE=1", "OPENCODE_SERVER_PASSWORD=p", driver.SessionVariable + "=real-" + filepath.Base(folder)}}
			if cli == "codex" {
				env.Arguments = []string{"-c", `cli_auth_credentials_store="file"`}
			}
			for name, content := range logins[cli] {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			unchanged := func(when string) {
				t.Helper()
				for name, content := range logins[cli] {
					if data, err := os.ReadFile(filepath.Join(folder, name)); err != nil || string(data) != content {
						t.Errorf("%s, %s is %q (%v)", when, name, data, err)
					}
				}
			}
			request := driver.SignInRequest{Service: "openai", Method: "chatgpt-headless"}
			if cli == "opencode" {
				first := driver.SignInRequest{Service: "openai", APIKey: "invented", Show: func(driver.SignInPrompt) {}}
				if err := driver.SignIn(t.Context(), cli, env, first); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			var shown driver.SignInPrompt
			middle, stop := context.WithCancel(ctx)
			request.Show = func(p driver.SignInPrompt) { shown = p; stop() }
			if err := driver.SignIn(middle, cli, env, request); err == nil || !strings.HasPrefix(shown.URL, "https://") {
				logs, _ := filepath.Glob(folder + "/.local/share/opencode/log/*.log")
				for _, path := range logs {
					data, _ := os.ReadFile(path)
					t.Logf("%s", data[max(0, len(data)-3000):])
				}
				t.Fatalf("it showed %+v and ended with %v", shown, err)
			}
			unchanged("after a sign-in that was cancelled")
			if shown.NeedsCode {
				codes := make(chan string, 1)
				request.Codes, request.Show = codes, func(driver.SignInPrompt) { codes <- "wrong#code" }
				if err := driver.SignIn(ctx, cli, env, request); err == nil || ctx.Err() != nil {
					t.Errorf("a wrong code ended with %v", err)
				}
				unchanged("after a wrong code")
			} else if shown.UserCode == "" {
				t.Errorf("no code to type: %+v", shown)
			}
			if login, err := driver.WhoAmI(ctx, cli, env); cli != "agy" && (err != nil || !login.SignedIn) {
				t.Errorf("afterwards: %+v %v", login, err)
			}
			if cli == "opencode" {
				if models, err := (driver.OpenCode{}).Models(ctx, env); err != nil || len(models) == 0 {
					t.Errorf("the models of a new server: %v %v", models, err)
				}
			}
		})
	}
}
