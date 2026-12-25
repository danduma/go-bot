package cliagents

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kami/internal/cliagents/driver"
)

func environments(t *testing.T) (Environments, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"home/.ssh", "home/.config/gh", "home/.config/opencode", "home/.local/bin", "home-restricted", "workspaces/one", "workspaces/channels/c1/job"} {
		if err := os.MkdirAll(filepath.Join(root, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "home", ".gitconfig"), []byte("[user]\n\tname = Owner\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := Environments{Folders: Folders{root}, Home: func(owner bool) []string {
		home := filepath.Join(root, "home-restricted")
		if owner {
			home = filepath.Join(root, "home")
		}
		// A home that names secrets must not bring them back.
		return []string{"HOME=" + home, "PATH=" + home + "/.local/bin:/usr/bin:/bin", "NPM_CONFIG_PREFIX=" + home + "/.local", "ANTHROPIC_API_KEY=from-home"}
	}}
	return e, root
}

func ownerSession(root string, account Account) Session {
	return Session{ID: "s1", Token: "token-1", Account: account, Version: "1.0.0", Workspace: filepath.Join(root, "workspaces", "one")}
}

func open(t *testing.T, e Environments, s Session) driver.Environment {
	t.Helper()
	environment, err := e.Open(s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Remove(s.ID) })
	return environment
}

func TestEachAccountHasItsOwnFolder(t *testing.T) {
	e, root := environments(t)
	for _, test := range []struct {
		cli      CLI
		variable string
	}{{Codex, "CODEX_HOME"}, {Claude, "CLAUDE_CONFIG_DIR"}} {
		first := open(t, e, ownerSession(root, NewAccount(test.cli, "one", SignedIn)))
		second := open(t, e, ownerSession(root, NewAccount(test.cli, "two", SignedIn)))
		a, b := first.Variable(test.variable), second.Variable(test.variable)
		if a == "" || a == b || a != first.Private {
			t.Errorf("%s: %s is %q and %q", test.cli, test.variable, a, b)
		}
		if slices.Contains(first.Access.Own, b) {
			t.Errorf("%s: one account may write in the other's folder", test.cli)
		}
	}
}

func TestSecretsStayOutOfTheEnvironment(t *testing.T) {
	e, root := environments(t)
	secrets := []string{"OPENAI_API_KEY", "CODEX_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
		"GEMINI_API_KEY", "GOOGLE_API_KEY", "OPENAI_BASE_URL", "ANTHROPIC_BASE_URL", "HOST_API_TOKEN", "SOMETHING_NOBODY_THOUGHT_OF"}
	for _, name := range secrets {
		t.Setenv(name, "secret-value")
	}
	t.Setenv("HTTPS_PROXY", "http://proxy:3128")
	for _, spec := range Specs() {
		session := ownerSession(root, NewAccount(spec.ID, "one", SignedIn))
		session.Variables = []string{"GITHUB_TOKEN=shared", "OPENAI_API_KEY=shared"}
		environment := open(t, e, session)
		for _, name := range secrets {
			if value := environment.Variable(name); value != "" {
				t.Errorf("%s gets %s=%s", spec.ID, name, value)
			}
		}
		for _, name := range []string{"HTTPS_PROXY", "GITHUB_TOKEN", "KAMI_SESSION", "TMPDIR", "PATH"} {
			if environment.Variable(name) == "" {
				t.Errorf("%s lacks %s", spec.ID, name)
			}
		}
		for _, want := range spec.Variables {
			if !slices.Contains(environment.Variables, want) {
				t.Errorf("%s lacks %s", spec.ID, want)
			}
		}
		seen := map[string]bool{}
		for _, entry := range environment.Variables {
			name, _, _ := strings.Cut(entry, "=")
			if seen[name] {
				t.Errorf("%s gets %s twice", spec.ID, name)
			}
			seen[name] = true
		}
	}
}

func TestAgyAndOpenCodeSeeTheSharedHomeAroundTheirOwnFolders(t *testing.T) {
	e, root := environments(t)
	t.Setenv("HOME", "/somewhere/else")
	for _, cli := range []CLI{Agy, OpenCode} {
		environment := open(t, e, ownerSession(root, NewAccount(cli, "one", SignedIn)))
		view := filepath.Join(e.Folders.Session("s1"), "home")
		home := view
		if cli == OpenCode {
			home = filepath.Join(root, "home")
		}
		if got := environment.Variable("HOME"); got != home {
			t.Errorf("%s: HOME is %s", cli, got)
		}
		if got := environment.Variable("XDG_CONFIG_HOME"); got != filepath.Join(view, ".config") {
			t.Errorf("%s: XDG_CONFIG_HOME is %s", cli, got)
		}
		if data, err := os.ReadFile(filepath.Join(view, ".gitconfig")); err != nil || !strings.Contains(string(data), "Owner") {
			t.Errorf("%s does not see the shared .gitconfig: %q %v", cli, data, err)
		}
		for _, name := range []string{".ssh", ".config/gh", ".local/bin"} {
			if got, _ := os.Readlink(filepath.Join(view, name)); got != filepath.Join(root, "home", name) {
				t.Errorf("%s: %s leads to %q", cli, name, got)
			}
		}
		spec, _ := SpecOf(cli)
		for _, name := range spec.Folders {
			if err := os.WriteFile(filepath.Join(view, name, "login"), []byte("x"), 0o600); err != nil {
				t.Error(err)
			}
			if _, err := os.Stat(filepath.Join(environment.Private, name, "login")); err != nil {
				t.Errorf("%s: %s is not in the account's folder: %v", cli, name, err)
			}
		}
	}
}

func TestSkillsAppearInEveryAccount(t *testing.T) {
	e, root := environments(t)
	skill := filepath.Join(e.Folders.Skills(), "probe")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, spec := range Specs() {
		environment := open(t, e, ownerSession(root, NewAccount(spec.ID, "one", SignedIn)))
		folder := environment.Private
		if spec.ID == Agy {
			folder = environment.Variable("HOME")
		}
		if _, err := os.Stat(filepath.Join(folder, spec.Skills, "probe")); err != nil {
			t.Errorf("%s: %v", spec.ID, err)
		}
	}
}

// The view follows the shared home, and leaves what the CLI wrote itself.
func TestViewIsRefreshed(t *testing.T) {
	e, root := environments(t)
	session := ownerSession(root, NewAccount(Agy, "one", SignedIn))
	open(t, e, session)
	view := filepath.Join(e.Folders.Session("s1"), "home")
	if err := errorsOf(os.WriteFile(filepath.Join(view, ".own"), []byte("mine"), 0o600), os.Remove(filepath.Join(root, "home", ".gitconfig")),
		os.WriteFile(filepath.Join(root, "home", ".npmrc"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	open(t, e, session)
	if data, _ := os.ReadFile(filepath.Join(view, ".own")); string(data) != "mine" {
		t.Error("the CLI's own file is gone")
	}
	if _, err := os.Lstat(filepath.Join(view, ".gitconfig")); err == nil {
		t.Error("a link to a removed file is left")
	}
	if _, err := os.Stat(filepath.Join(view, ".npmrc")); err != nil {
		t.Error("a new file of the shared home is missing:", err)
	}
}

func errorsOf(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// A CLI can replace any folder it may write in by a link. The Host, which is not
// confined, must not follow it.
func TestPlantedLinksDoNotLeadTheHostAstray(t *testing.T) {
	e, root := environments(t)
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, spec := range Specs() {
		session := ownerSession(root, NewAccount(spec.ID, "one", SignedIn))
		environment := open(t, e, session)
		folders := []string{environment.Private}
		if spec.Private == "" {
			folders = append(folders, filepath.Join(e.Folders.Session("s1"), "home"))
		}
		for _, folder := range folders {
			for _, name := range []string{".config", ".local", ".agents", "skills", ".gemini"} {
				if err := os.RemoveAll(filepath.Join(folder, name)); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(folder, name)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := e.Open(session); err != nil {
			t.Errorf("%s: %v", spec.ID, err)
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("%s: the Host wrote %v outside", spec.ID, entries)
		}
	}
}

func TestBoundsOfTheOwnersTask(t *testing.T) {
	e, root := environments(t)
	session := ownerSession(root, NewAccount(Codex, "one", SignedIn))
	session.AlsoWrite = []string{filepath.Join(root, "workspaces", "repo", ".git")}
	environment := open(t, e, session)
	access := environment.Access
	private := filepath.Join(root, ".dsh")
	if !access.Owner || !slices.Equal(access.Hidden, []string{private}) {
		t.Fatalf("access = %+v", access)
	}
	if want := []string{session.AlsoWrite[0], session.Workspace, filepath.Join(root, "home")}; !slices.Equal(access.Write, want) {
		t.Fatalf("may write %q, want %q", access.Write, want)
	}
	// Kami's own record of the session is beside these folders, out of reach.
	record := e.Folders.Session("s1")
	for _, folder := range slices.Concat(access.Own, access.Read, access.Write, access.Look) {
		if relative, err := filepath.Rel(folder, filepath.Join(record, "journal.jsonl")); err == nil && filepath.IsLocal(relative) {
			t.Errorf("%s gives access to the journal", folder)
		}
	}
	session.ReadOnly = true
	access = open(t, e, session).Access
	if len(access.Write) != 0 || !slices.Contains(access.Look, session.Workspace) {
		t.Fatalf("read-only access = %+v", access)
	}
}

func TestBoundsOfAChannelsTask(t *testing.T) {
	e, root := environments(t)
	channel := filepath.Join(root, "workspaces", "channels", "c1")
	account := NewAccount(Claude, "one", SignedIn)
	session := Session{ID: "s2", Token: "token-2", Account: account, Version: "1.0.0", Channel: channel, Workspace: filepath.Join(channel, "job"), Variables: []string{"GITHUB_TOKEN=shared"}}
	if _, err := e.Open(session); err == nil {
		t.Error("a channel's task may use the owner's account")
	}
	session.Account.ForChannels = true
	environment := open(t, e, session)
	access := environment.Access
	if access.Owner || environment.Variable("GITHUB_TOKEN") != "" || environment.Variable("HOME") != filepath.Join(root, "home-restricted") {
		t.Fatalf("environment = %+v", environment)
	}
	if want := []string{session.Workspace, filepath.Join(root, "home-restricted")}; !slices.Equal(access.Write, want) {
		t.Fatalf("may write %q, want %q", access.Write, want)
	}
	if _, err := os.Lstat(filepath.Join(environment.Private, "skills")); err == nil {
		t.Error("the owner's skills are linked")
	}
	for _, folder := range []string{filepath.Join(root, "home"), filepath.Join(channel, "..", "c2"), root} {
		wider := session
		wider.AlsoWrite = []string{folder}
		if _, err := e.Open(wider); err == nil {
			t.Errorf("a channel's task may work in %s", folder)
		}
	}
	own := ownerSession(root, session.Account)
	if _, err := e.Open(own); err == nil {
		t.Error("the owner's task may use an account that others can change")
	}
}

func TestACLIThatNeedsTerminalsIsOnlyForTheOwner(t *testing.T) {
	e, root := environments(t)
	channel := filepath.Join(root, "workspaces", "channels", "c1")
	for _, spec := range Specs() {
		account := NewAccount(spec.ID, "one", SignedIn)
		account.ForChannels = true
		_, err := e.Open(Session{ID: "s3", Token: "token-3", Account: account, Version: "1.0.0", Channel: channel, Workspace: channel})
		if refused := err != nil && strings.Contains(err.Error(), spec.Name+" cannot work for a channel"); refused != (spec.ID == Agy) {
			t.Errorf("%s in a channel: %v", spec.Name, err)
		}
	}
}

// The groups are how the processes of a session are found, so two sessions must not
// share them, and ordinary groups must not be among them.
func TestEverySessionHasItsOwnGroups(t *testing.T) {
	e, root := environments(t)
	seen := map[string]bool{}
	for range 200 {
		session := ownerSession(root, NewAccount(Codex, "one", SignedIn))
		session.Token = rand.Text()
		groups := open(t, e, session).Access.Groups
		if key := fmt.Sprint(groups); seen[key] || len(groups) != 2 || groups[0] == groups[1] {
			t.Fatalf("groups %v", groups)
		} else {
			seen[key] = true
		}
		if again := open(t, e, session).Access.Groups; !slices.Equal(groups, again) {
			t.Fatalf("groups %v, then %v", groups, again)
		}
		if slices.Min(groups) < 20000 || slices.Max(groups) >= 60000 {
			t.Fatalf("groups %v", groups)
		}
	}
}

func TestInvalidSessionsAreRefused(t *testing.T) {
	e, root := environments(t)
	for name, change := range map[string]func(*Session){
		"id":      func(s *Session) { s.ID = "../x" },
		"account": func(s *Session) { s.Account.ID = "a/b" },
		"version": func(s *Session) { s.Version = "../../x" },
		"token":   func(s *Session) { s.Token = "" },
		"cli":     func(s *Session) { s.Account.CLI = "gemini" },
	} {
		session := ownerSession(root, NewAccount(Codex, "one", SignedIn))
		change(&session)
		if _, err := e.Open(session); err == nil {
			t.Errorf("an invalid %s was accepted", name)
		}
	}
	if e.Remove("../..") == nil {
		t.Error("removed a folder that is not a session's")
	}
}

func TestSpecs(t *testing.T) {
	for _, spec := range Specs() {
		for _, architecture := range []string{"amd64", "arm64"} {
			if program, err := spec.Program("/installs/x", architecture); err != nil || !strings.HasPrefix(program, "/installs/x/") {
				t.Errorf("%s on %s: %q %v", spec.ID, architecture, program, err)
			}
		}
		if (spec.Private == "") == (len(spec.Folders) == 0) || spec.Skills == "" || (spec.Package == "") == (spec.Manifest == "") {
			t.Errorf("%s: %+v", spec.ID, spec)
		}
	}
	if _, err := specs[0].Program("/x", "riscv64"); err == nil {
		t.Error("a computer without a build was accepted")
	}
}
