package host

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"

	"kami/internal/accountsettings"
	"kami/internal/cliagents"
	"kami/internal/connectors"
	"kami/internal/localstate"
	"kami/internal/modelauth"
	"kami/internal/modelsettings"
)

// waitingSignIn is something that the owner has to sign in to.
type waitingSignIn struct {
	Kind    string `json:"kind"` // connection, server, agent or model
	ID      string `json:"id"`
	Name    string `json:"name"`
	Service string `json:"service,omitempty"`
	Account string `json:"account,omitempty"`
	Error   string `json:"error,omitempty"`
}

// signInState is a sign-in and how it stands. Neither needed nor works means that it
// is not known yet, as for a server that is connecting, or that the owner ended it.
type signInState struct {
	waitingSignIn
	needed, works bool
}

func (s signInState) key() string { return s.Kind + ":" + s.ID }

func (d *approvalDesk) signIns() ([]signInState, error) {
	list, err := d.connections()
	if err != nil {
		return nil, err
	}
	out, known := []signInState{}, map[string]bool{}
	for _, c := range list {
		known[c.ID] = true
		out = append(out, signInState{waitingSignIn{Kind: "connection", ID: c.ID, Name: c.Name, Service: c.Service, Account: c.Account, Error: c.Error},
			c.Status == connectors.NeedsSignIn, c.Status == connectors.Connected})
	}
	for _, server := range d.servers() {
		if !known[server.Name] {
			out = append(out, signInState{waitingSignIn{Kind: "server", ID: server.Name, Name: server.Name},
				server.Status.State == "waiting-authorization", server.Status.State == "connected"})
		}
	}
	if d.agents != nil {
		accounts, err := d.agents()
		if err != nil { // The rest of the list does not depend on the agents.
			slog.Warn("read the agents' sign-ins", "error", err)
		}
		for _, account := range accounts {
			out = append(out, agentSignIn(account))
		}
	}
	if d.models != nil {
		out = append(out, d.models()...)
	}
	return out, nil
}

func agentSignIn(s cliagents.AccountStatus) signInState {
	account := s.Account
	out := signInState{waitingSignIn: waitingSignIn{Kind: "agent", ID: account.ID, Name: account.Name, Service: string(account.CLI), Error: s.QuotaError}}
	attempt := cliagents.SignInState("")
	if s.SignIn != nil {
		attempt = s.SignIn.State
	}
	if account.Login != nil {
		out.Account = account.Login.Name
	}
	// After a start of the Host only an answer of the vendor shows that a login works.
	out.works = s.SignedIn && (!s.Quota.CheckedAt.IsZero() || attempt == cliagents.SignInDone)
	switch {
	case s.SignedIn || !account.Enabled || account.Source != cliagents.SignedIn:
	case account.Login != nil:
		out.needed = !account.Login.Out // Otherwise the owner signed out.
	default: // The owner is not reminded of what they are just doing.
		out.needed = attempt != cliagents.Installing && attempt != cliagents.WaitingForYou && attempt != cliagents.Checking
	}
	return out
}

// modelSignIns are the ChatGPT accounts of the model settings.
func modelSignIns(settings *accountsettings.Store, oauth *modelauth.Manager) []signInState {
	out := []signInState{}
	for id, endpoint := range settings.ModelSnapshot().Catalog.Endpoints {
		if endpoint.AuthType != modelsettings.OAuthAuth {
			continue
		}
		grant, _ := oauth.Grant(endpoint.CredentialKey) // One that cannot be read needs a sign-in.
		works := endpoint.ConnectionStatus == "connected"
		out = append(out, signInState{waitingSignIn{Kind: "model", ID: id, Name: endpoint.Name, Service: endpoint.Provider, Account: endpoint.AccountLabel}, !works && !grant.SignedOut, works})
	}
	slices.SortFunc(out, func(a, b signInState) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// signInsChanged is called when a sign-in may have become necessary or was done. It
// returns at once, because callers can hold locks that signIns needs.
func (d *approvalDesk) signInsChanged() {
	waitingChanged(d.native)
	d.lookAtSignIns()
}

func (d *approvalDesk) lookAtSignIns() {
	select {
	case d.look <- struct{}{}:
	default:
	}
}

// agentEvent passes on what the agents tell.
func (d *approvalDesk) agentEvent(name string, data any) {
	d.native.PublishHostEvent(name, data)
	switch {
	case strings.HasPrefix(name, "agent.signin.") || strings.HasPrefix(name, "agent.account."):
		d.signInsChanged()
	case name == "agent.quota.changed": // The vendor took the login.
		d.lookAtSignIns()
	}
}

// watchSignIns puts sign-ins that become necessary on the phone, until ctx ends.
func (d *approvalDesk) watchSignIns(ctx context.Context) {
	for {
		if err := d.announceSignIns(); err != nil {
			slog.Error("announce the sign-ins", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-d.look:
		}
	}
}

// announceSignIns gives each sign-in one phone notice until it has worked again. What
// was announced is saved, so that a restart does not repeat it.
func (d *approvalDesk) announceSignIns() error {
	list, err := d.signIns()
	if err != nil {
		return err
	}
	var before []string
	data, err := os.ReadFile(d.announced)
	if err == nil {
		err = json.Unmarshal(data, &before)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("read which sign-ins were announced", "error", err) // It is written anew below.
	}
	after := slices.Clone(before)
	for _, s := range list {
		switch told := slices.Contains(after, s.key()); {
		case s.works && told:
			after = slices.DeleteFunc(after, func(key string) bool { return key == s.key() })
		case s.needed && !told:
			if err := d.pages.AddNotice(d.mainChat(), "Sign in to "+s.Name); err != nil {
				return err
			}
			after = append(after, s.key())
		}
	}
	if slices.Equal(before, after) {
		return nil
	}
	if data, err = json.Marshal(after); err != nil {
		return err
	}
	return localstate.WritePrivate(d.announced, data)
}
