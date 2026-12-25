package host

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/internal/accountsettings"
	"kami/internal/cliagents"
	"kami/internal/connectors"
	"kami/internal/credentials"
	"kami/internal/modelauth"
	"kami/internal/modelsettings"
	mcpconfig "kami/mcp"
	"kami/thirdparty/openaioauth"
)

// waitingNames are the sign-ins in GET /v1/waiting.
func (f *deskFixture) waitingNames() []string {
	f.t.Helper()
	var waiting struct{ SignIns []waitingSignIn }
	if err := json.Unmarshal([]byte(f.call(f.handler(), "GET", waitingPath, "", 200)), &waiting); err != nil {
		f.t.Fatal(err)
	}
	out := []string{}
	for _, s := range waiting.SignIns {
		out = append(out, s.Kind+":"+s.Name)
	}
	return out
}

func (f *deskFixture) noticeTexts() []string {
	out := []string{}
	notices, _ := f.pages.NoticesAfter(0)
	for _, n := range notices {
		if n.SessionID != f.chat {
			f.t.Fatalf("the notice opens %q", n.SessionID)
		}
		out = append(out, n.Text)
	}
	return out
}

func sameList(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: got %q, want %q", what, got, want)
	}
}

func signInFixture(t *testing.T) *deskFixture {
	f := newDeskFixture(t, "All right.")
	f.mainChat = func() string { return f.chat }
	f.connections = func() ([]connectors.Connection, error) { return nil, nil }
	f.servers = func() []mcpconfig.ManagedServerView { return nil }
	return f
}

func TestOnlyAgentsThatNeedTheOwnerWaitForASignIn(t *testing.T) {
	f := signInFixture(t)
	status := func(name string, change func(*cliagents.AccountStatus)) cliagents.AccountStatus {
		s := cliagents.AccountStatus{Account: cliagents.Account{ID: name, Name: name, CLI: cliagents.Codex, Enabled: true, Source: cliagents.SignedIn, Login: &cliagents.Login{Name: "a@example.com"}}}
		change(&s)
		return s
	}
	f.agents = func() ([]cliagents.AccountStatus, error) {
		return []cliagents.AccountStatus{
			status("refused", func(s *cliagents.AccountStatus) { s.QuotaError = "Login expired" }),
			status("never", func(s *cliagents.AccountStatus) { s.Account.Login = nil }),
			status("works", func(s *cliagents.AccountStatus) { s.SignedIn = true }),
			status("signed out", func(s *cliagents.AccountStatus) { s.Account.Login.Out = true }),
			status("off", func(s *cliagents.AccountStatus) { s.Account.Enabled = false }),
			status("keys", func(s *cliagents.AccountStatus) { s.Account.Source = cliagents.KamiSettings }),
			status("being added", func(s *cliagents.AccountStatus) {
				s.Account.Login, s.SignIn = nil, &cliagents.SignInAttempt{State: cliagents.WaitingForYou}
			}),
			status("given up", func(s *cliagents.AccountStatus) {
				s.Account.Login, s.SignIn = nil, &cliagents.SignInAttempt{State: cliagents.SignInExpired}
			}),
		}, nil
	}
	sameList(t, "waiting", f.waitingNames(), []string{"agent:refused", "agent:never", "agent:given up"})
}

func TestAChatGPTModelWaitsUntilItIsSignedInAndNotAfterADisconnect(t *testing.T) {
	f := signInFixture(t)
	settings, secrets := hostTestAccount(t)
	oauth := modelauth.New(secrets, nil, nil)
	f.models = func() []signInState { return modelSignIns(settings, oauth) }
	if err := settings.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		state.Catalog = modelsettings.Catalog{Endpoints: map[string]modelsettings.Endpoint{
			"8b4a8a53-04f4-4a75-8a3f-3f6a4f0d2a11": {Name: "ChatGPT", AuthType: modelsettings.OAuthAuth, Provider: modelsettings.OpenAIProvider, Models: []string{"one"}},
			"8b4a8a53-04f4-4a75-8a3f-3f6a4f0d2a12": {Name: "Mine", BaseURL: "https://models.example/v1", APIKey: "invented", Models: []string{"two"}},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sameList(t, "never signed in", f.waitingNames(), []string{"model:ChatGPT"})

	key := chatGPTKey(t, settings)
	save := func(g modelauth.Grant) {
		if _, err := secrets.ModifyRecord(t.Context(), key, func(*credentials.Record) (*credentials.Record, error) { return g.Record(), nil }); err != nil {
			t.Fatal(err)
		}
	}
	grant := modelauth.Grant{Provider: modelauth.Provider, Issuer: "https://issuer.example", ClientID: "app", Subject: "one", AccessToken: "invented", RefreshToken: "invented",
		ExpiresAt: time.Now().Add(time.Hour), Scopes: strings.Fields(openaioauth.Scopes)}
	save(grant)
	sameList(t, "signed in", f.waitingNames(), []string{})
	save(grant.WithoutTokens())
	sameList(t, "after OpenAI ended the login", f.waitingNames(), []string{"model:ChatGPT"})
	save(grant)
	if err := oauth.Disconnect(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	sameList(t, "after the owner disconnected it", f.waitingNames(), []string{})
}

func TestASignInIsAnnouncedOnceUntilItWorkedAgain(t *testing.T) {
	f := signInFixture(t)
	state := "connecting"
	f.servers = func() []mcpconfig.ManagedServerView {
		return []mcpconfig.ManagedServerView{{Name: "notes", Status: mcpconfig.ManagedServerStatus{State: state}}}
	}
	check := func(d *approvalDesk, now string) {
		state = now
		if err := d.announceSignIns(); err != nil {
			t.Fatal(err)
		}
	}
	check(f.approvalDesk, "waiting-authorization")
	check(f.approvalDesk, "waiting-authorization")
	sameList(t, "notices", f.noticeTexts(), []string{"Sign in to notes"})

	// A restart, after which the server is not connected at once.
	again := &approvalDesk{native: f.native, pages: f.pages, announced: f.announced, mainChat: f.mainChat, connections: f.connections, servers: f.servers}
	check(again, "connecting")
	check(again, "waiting-authorization")
	sameList(t, "notices after a restart", f.noticeTexts(), []string{"Sign in to notes"})

	check(again, "connected")
	check(again, "waiting-authorization")
	sameList(t, "notices after it had worked", f.noticeTexts(), []string{"Sign in to notes", "Sign in to notes"})
}

func TestAChangeOfASignInReachesThePhoneAndTheBell(t *testing.T) {
	f := signInFixture(t)
	f.agents = func() ([]cliagents.AccountStatus, error) {
		return []cliagents.AccountStatus{{Account: cliagents.Account{ID: "a", Name: "Codex", CLI: cliagents.Codex, Enabled: true, Source: cliagents.SignedIn}}}, nil
	}
	events, stop := f.native.SubscribeHostEvents()
	defer stop()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.watchSignIns(ctx) }()
	defer func() { cancel(); <-done }()
	f.agentEvent("agent.signin.needed", cliagents.AccountEvent{CLI: cliagents.Codex, AccountID: "a"})
	for _, want := range []string{"agent.signin.needed", "waiting.changed"} {
		for found := false; !found; {
			select {
			case event := <-events:
				found = event.Type == want
			case <-time.After(5 * time.Second):
				t.Fatal("not on the stream: " + want)
			}
		}
	}
	waitBackground(t, func() bool { return slices.Equal(f.noticeTexts(), []string{"Sign in to Codex"}) })
}

func chatGPTKey(t *testing.T, settings *accountsettings.Store) string {
	t.Helper()
	for _, endpoint := range settings.ModelSnapshot().Catalog.Endpoints {
		if endpoint.AuthType == modelsettings.OAuthAuth {
			return endpoint.CredentialKey
		}
	}
	t.Fatal("no ChatGPT endpoint")
	return ""
}
