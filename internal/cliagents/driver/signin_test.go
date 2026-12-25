package driver_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// scriptedCLI is a program with its own folder that does what the script says.
func scriptedCLI(t *testing.T, script string) driver.Environment {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cli")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	return driver.Environment{Binary: path, Private: folder, Files: t.TempDir(), Programs: clifixture.Unconfined{},
		Variables: []string{"PATH=/usr/bin:/bin", "FOLDER=" + folder, driver.SessionVariable + "=sign-in-" + filepath.Base(folder)}}
}

// These are the words of codex 0.180.0.
const codexSigningIn = `while read -r line; do case "$line" in
*'"initialize"'*) echo '{"id":1,"result":{"userAgent":"kami"}}';;
*account/login/start*) echo '{"id":2,"result":{"type":"chatgptDeviceCode","loginId":"L","verificationUrl":"https://auth.openai.com/codex/device","userCode":"LEA9-UNIVS"}}'
echo '{"method":"account/login/completed","params":{"loginId":"earlier","success":true,"error":null}}'
echo '{"method":"account/login/completed","params":{"loginId":"L",OUTCOME}}';;
*account/read*) echo '{"id":2,ACCOUNT}';;
*account/logout*) echo '{"id":2,"result":{}}'; rm "$FOLDER/auth.json";;
esac; done`

func TestCodexSignsInWithACode(t *testing.T) {
	var shown []driver.SignInPrompt
	request := driver.SignInRequest{Show: func(p driver.SignInPrompt) { shown = append(shown, p) }}
	env := scriptedCLI(t, strings.ReplaceAll(codexSigningIn, "OUTCOME", `"success":true,"error":null`))
	if err := driver.SignIn(t.Context(), "codex", env, request); err != nil {
		t.Fatal(err)
	}
	if want := (driver.SignInPrompt{URL: "https://auth.openai.com/codex/device", UserCode: "LEA9-UNIVS"}); !slices.Equal(shown, []driver.SignInPrompt{want}) {
		t.Errorf("shown: %+v", shown)
	}
	env = scriptedCLI(t, strings.ReplaceAll(codexSigningIn, "OUTCOME", `"success":false,"error":"Login was not completed"`))
	if err := driver.SignIn(t.Context(), "codex", env, request); err == nil || !strings.Contains(err.Error(), "Login was not completed") {
		t.Errorf("a refused sign-in: %v", err)
	}
}

func TestCodexSaysWhoIsSignedIn(t *testing.T) {
	read := func(answer string) driver.Login {
		t.Helper()
		login, err := driver.WhoAmI(t.Context(), "codex", scriptedCLI(t, strings.ReplaceAll(codexSigningIn, "ACCOUNT", answer)))
		if err != nil {
			t.Fatal(err)
		}
		return login
	}
	account := func(workspace string) string {
		return `"result":{"account":{"type":"chatgpt","email":"a@example.com","planType":"plus","workspaceName":` + workspace + `},"userId":"U"}`
	}
	own, work := read(account("null")), read(account(`"Work"`))
	if !own.SignedIn || own.Name != "a@example.com" || own.Plan != "plus" || own.Keys[""] == "" || own.Keys[""] == work.Keys[""] {
		t.Errorf("own %+v, at work %+v", own, work)
	}
	for _, answer := range []string{`"result":{"account":null,"userId":null,"requiresOpenaiAuth":true}`,
		`"error":{"code":-32603,"message":"Your access token could not be refreshed. Please log out and sign in again."}`} {
		if login := read(answer); login.SignedIn {
			t.Errorf("%s: %+v", answer, login)
		}
	}
}

// Claude Code 2.1.357 writes the question for the code without an end of the line.
const claudeSigningIn = `case "$*" in
"auth login --claudeai") echo 'Opening browser to sign in…'
echo "If the browser didn't open, visit:"; echo 'https://claude.ai/oauth/authorize?x=1'; printf 'Paste code here if prompted > '
read -r code; if [ "$code" = 'right#code' ]; then echo '{"claudeAiOauth":{"accessToken":"new"}}' > "$FOLDER/.credentials.json"; echo 'Login successful.'; exit 0; fi
echo "Couldn't log in: That code wasn't accepted." >&2; exit 1;;
"auth status") if [ -f "$FOLDER/.credentials.json" ]; then
echo '{'; echo '"loggedIn": true, "authMethod": "claude.ai", "email": "a@example.com", "orgId": "O", "subscriptionType": "max"'; echo '}'
else echo '{"loggedIn": false, "authMethod": "none"}'; exit 1; fi;;
"auth logout") rm "$FOLDER/.credentials.json";;
esac`

const agySigningIn = `case "$*" in
"login --no-browser") echo 'Open this URL in a browser to sign in with Google:'; echo; echo '  https://accounts.google.com/o/oauth2/auth?x=1'; echo
echo 'Paste the authorization code (or full callback URL) and press Enter:'
read -r code; if [ "$code" = 'right#code' ]; then exit 0; fi
echo 'E1225 16:30:33 unified_oauth.go:278] unifiedOAuth: token exchange failed' >&2; echo "Error: That code wasn't accepted." >&2; exit 1;;
esac`

func TestSigningInOnAPageWithACodeToBringBack(t *testing.T) {
	for cli, script := range map[string]string{"claude": claudeSigningIn, "agy": agySigningIn} {
		for code, wanted := range map[string]string{"right#code": "", "wrong": "That code wasn't accepted."} {
			codes := make(chan string, 1)
			var shown driver.SignInPrompt
			err := driver.SignIn(t.Context(), cli, scriptedCLI(t, script), driver.SignInRequest{Codes: codes, Show: func(p driver.SignInPrompt) { shown = p; codes <- code }})
			if !strings.HasPrefix(shown.URL, "https://") || !strings.HasSuffix(shown.URL, "?x=1") || !shown.NeedsCode {
				t.Errorf("%s: shown %+v", cli, shown)
			}
			if wanted == "" && err != nil || wanted != "" && (err == nil || !strings.HasSuffix(err.Error(), wanted) || strings.Contains(err.Error(), "E1225")) {
				t.Errorf("%s with the code %s: %v", cli, code, err)
			}
		}
		// Nobody comes back from the page.
		ctx, cancel := context.WithCancel(t.Context())
		err := driver.SignIn(ctx, cli, scriptedCLI(t, script), driver.SignInRequest{Show: func(driver.SignInPrompt) { cancel() }})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s, cancelled: %v", cli, err)
		}
	}
}

func TestClaudesLoginIsPutBack(t *testing.T) {
	env := scriptedCLI(t, claudeSigningIn)
	who := func() driver.Login {
		t.Helper()
		login, err := driver.WhoAmI(t.Context(), "claude", env)
		if err != nil {
			t.Fatal(err)
		}
		return login
	}
	put := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(env.Private, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(env.Private, name))
		return string(data)
	}
	save := func() *driver.SavedLogin {
		t.Helper()
		saved, err := driver.SaveLogin(t.Context(), "claude", env)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	if login := who(); login.SignedIn {
		t.Fatalf("signed in from the start: %+v", login)
	}
	none := save()
	put(".credentials.json", "old")
	put(".claude.json", `{"oauthAccount":{"emailAddress":"old"},"count":12345678901234567890}`)
	saved := save()
	put(".credentials.json", "new and longer")
	put(".claude.json", `{"oauthAccount":{"emailAddress":"new"},"count":12345678901234567890,"since":true}`)
	if err := saved.Restore(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	settings := read(".claude.json")
	if read(".credentials.json") != "old" || !strings.Contains(settings, `"old"`) || !strings.Contains(settings, "since") || !strings.Contains(settings, "12345678901234567890") {
		t.Errorf("put back %q and %s", read(".credentials.json"), settings)
	}
	if err := none.Restore(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	if login := who(); login.SignedIn || strings.Contains(read(".claude.json"), "oauthAccount") {
		t.Errorf("after going back to no login: %+v %s", login, read(".claude.json"))
	}
	put(".credentials.json", "again")
	if err := driver.SignOut(t.Context(), "claude", env); err != nil {
		t.Fatal(err)
	}
	if who().SignedIn {
		t.Error("still signed in")
	}
}

func TestAgysUse(t *testing.T) {
	read := func(output, complaint string) (driver.Quota, error) {
		return driver.ACP{}.Quota(t.Context(), scriptedCLI(t, `[ "$*" = "usage --json" ] || exit 9
cat <<'END'
`+output+"\nEND\n"+complaint))
	}
	// As far as is known; see docs/agents.md.
	const plain = `{"email":"a@example.com","plan":"Pro","project_id":"P","groups":[
{"name":"Gemini","buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":0,"reset_time":"2026-12-25T18:00:00Z"},{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.755,"reset_time":"2026-12-30T18:00:00Z"}]},
{"name":"Claude","buckets":[{"id":"claude-weekly","remaining_fraction":LEFT,"reset_time":1798740000},{"id":"off","disabled":true,"remaining_fraction":0}]},
{"name":"Old","disabled":true,"buckets":[{"window":"5h","remaining_fraction":1}]}]}`
	for _, output := range []string{plain, `{"status":"SUCCESS","command":{"name":"usage","data":` + plain + `}}`} {
		quota, err := read(strings.ReplaceAll(output, "LEFT", "0.5"), "")
		if err != nil || !quota.Known || quota.Blocked || quota.Plan != "Pro" || len(quota.Windows) != 3 {
			t.Fatalf("%+v %v", quota, err)
		}
		names := []string{}
		for _, w := range quota.Windows {
			names = append(names, fmt.Sprintf("%s %g %s", w.Name, w.UsedPercent, w.ResetsAt.Format("2 15:04")))
		}
		if want := []string{"5h Gemini 100 25 18:00", "weekly Claude 50 31 18:00", "weekly Gemini 24.5 30 18:00"}; !slices.Equal(names, want) {
			t.Errorf("%q, want %q", names, want)
		}
	}
	if quota, err := read(strings.ReplaceAll(plain, "LEFT", "0"), ""); err != nil || !quota.Blocked {
		t.Errorf("with nothing left of any: %+v %v", quota, err)
	}
	if quota, err := read(`{"something":"else"}`, ""); err != nil || quota.Known {
		t.Errorf("nothing about limits: %+v %v", quota, err)
	}
	if _, err := read("", "echo 'Error: Please sign in to view account usage. Launch the CLI without arguments to sign in.' >&2; exit 1"); codeOf(err) != driver.SignInNeeded {
		t.Errorf("signed out: %v", err)
	}
}

const openCodeLogins = "KAMI_TEST_OPENCODE_LOGINS"

func TestOpenCodeAccountsProcess(t *testing.T) {
	if path := os.Getenv(openCodeLogins); path != "" {
		fmt.Fprintln(os.Stderr, clifixture.ServeOpenCode(path, ""))
		os.Exit(86)
	}
}

func TestOpenCodesLogins(t *testing.T) {
	defer driver.WaitForOpenCode(time.Second)()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	path := filepath.Join(folder, "logins.json")
	env := driver.Environment{Binary: program, Arguments: []string{"-test.run=^TestOpenCodeAccountsProcess$"}, Files: folder, Private: folder, Programs: clifixture.Unconfined{},
		Variables: []string{openCodeLogins + "=" + path, "OPENCODE_SERVER_PASSWORD=p", driver.SessionVariable + "=logins-" + filepath.Base(folder)}}
	keys := func() (all []string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var logins []struct {
			Active bool
			Value  struct{ Key string }
		}
		if err := json.Unmarshal(data, &logins); err != nil {
			t.Fatal(err)
		}
		for _, login := range logins {
			if login.Active {
				all = append(all, login.Value.Key)
			} else {
				all = append(all, "("+login.Value.Key+")")
			}
		}
		return all
	}
	expect := func(what string, want ...string) {
		t.Helper()
		if got := keys(); !slices.Equal(got, want) {
			t.Fatalf("%s: %q, want %q", what, got, want)
		}
	}
	signIn := func(r driver.SignInRequest) (driver.SignInPrompt, error) {
		var shown driver.SignInPrompt
		r.Show = func(p driver.SignInPrompt) { shown = p }
		return shown, driver.SignIn(t.Context(), "opencode", env, r)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = signIn(driver.SignInRequest{Service: "example", APIKey: "first"})
	must(err)
	expect("a key", "first")
	login, err := driver.WhoAmI(t.Context(), "opencode", env)
	must(err)
	if !login.SignedIn || login.Keys["example"] == "" {
		t.Errorf("%+v", login)
	}

	saved, err := driver.SaveLogin(t.Context(), "opencode", env)
	must(err)
	prompt := make(chan driver.SignInPrompt, 1)
	must(driver.SignIn(t.Context(), "opencode", env, driver.SignInRequest{Service: "example", Show: func(p driver.SignInPrompt) { prompt <- p }}))
	if p := <-prompt; p != (driver.SignInPrompt{URL: "https://example.com/device", UserCode: "JTLK-MMGK"}) {
		t.Errorf("shown %+v", p)
	}
	expect("a page", "(first)", "from the page")
	must(saved.Restore(t.Context(), env))
	expect("put back", "first")

	codes := make(chan string, 1)
	codes <- "right"
	shown, err := signIn(driver.SignInRequest{Service: "example", Method: "code", Codes: codes})
	must(err)
	if !shown.NeedsCode || shown.UserCode != "" {
		t.Errorf("shown %+v", shown)
	}
	must(saved.Forget(t.Context(), env))
	expect("a code, and the earlier login forgotten", "from the code")
	codes <- "late"
	if _, err = signIn(driver.SignInRequest{Service: "example", Method: "code", Codes: codes}); codeOf(err) != driver.SignInExpired {
		t.Errorf("too late: %v", err)
	}
	if _, err = signIn(driver.SignInRequest{Service: "keys"}); err == nil || !strings.Contains(err.Error(), "needs an API key") {
		t.Errorf("a service without a page: %v", err)
	}

	must(driver.SetOpenCodeKeys(t.Context(), env, []driver.OpenCodeKey{{Service: "example", Key: "one"}, {Service: "keys", Key: "two"}}))
	expect("the keys of the settings", "one", "two")
	if err := driver.SetOpenCodeKeys(t.Context(), env, []driver.OpenCodeKey{{Service: "example", Key: "three"}, {Service: "keys", Key: "refused"}}); err == nil {
		t.Error("a refused key went through")
	}
	if got := keys(); len(got) != 2 || strings.Contains(strings.Join(got, ""), "three") {
		t.Errorf("after a refused key: %q", got)
	}
	must(driver.SignOut(t.Context(), "opencode", env))
	expect("signed out")
}
