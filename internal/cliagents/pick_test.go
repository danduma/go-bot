package cliagents

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/internal/cliagents/driver"
)

var pickTime = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

// The lists are as the CLIs gave them on 2026-12-25, shortened.
var pickModels = map[CLI][]driver.Model{
	Codex: {{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Default: true}, {ID: "gpt-6.1-astra", Name: "GPT-6.1-Astra"}},
	Claude: {{ID: "default", Name: "Default (recommended)", Description: "Use the default model (currently Opus 5.6) · $4/$20 per Mtok", Default: true},
		{ID: "opus", Name: "Opus", Description: "Opus 5.6 · For complex work and everyday tasks"},
		{ID: "sonnet", Name: "Sonnet", Description: "Sonnet 5.6 · Cheaper than Opus"}},
	Agy:      {{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Default: true}, {ID: "claude-sonnet-5-6", Name: "Claude Sonnet 5.6"}},
	OpenCode: {{ID: "openai/gpt-6.1-sol", Name: "GPT-6.1 Sol", Default: true}},
}

// ready is an account that can work. Its id is also its name, in capitals.
func ready(cli CLI, id string, windows ...driver.Window) AccountStatus {
	return AccountStatus{Account: Account{ID: id, CLI: cli, Name: strings.ToUpper(id), Enabled: true, Source: SignedIn}, SignedIn: true,
		Models: pickModels[cli], Quota: driver.Quota{Known: len(windows) > 0, Windows: windows, CheckedAt: pickTime.Add(-2 * time.Hour)}}
}

func but(status AccountStatus, change func(*AccountStatus)) AccountStatus {
	change(&status)
	return status
}

func blocked(status AccountStatus) AccountStatus {
	return but(status, func(s *AccountStatus) { s.Quota.Blocked = true })
}

// window begins again after so many hours; 0 is for one that does not say when.
func window(name string, used float64, hours int) driver.Window {
	w := driver.Window{Name: name, UsedPercent: used}
	if hours != 0 {
		w.ResetsAt = pickTime.Add(time.Duration(hours) * time.Hour)
	}
	return w
}

func ofModel(name string, used float64, hours int) driver.Window {
	w := window(name, used, hours)
	w.Partial = true
	return w
}

func TestPick(t *testing.T) {
	codex, claude, agy, key := ready(Codex, "codex1"), ready(Claude, "claude1"), ready(Agy, "agy1"), ready(OpenCode, "key1")
	off := but(ready(Codex, "off"), func(s *AccountStatus) { s.Account.Enabled = false })
	out := but(ready(Codex, "out"), func(s *AccountStatus) { s.SignedIn = false })
	unread := but(ready(Claude, "unread"), func(s *AccountStatus) { s.Models = nil })
	shared := but(ready(Claude, "shared"), func(s *AccountStatus) { s.Account.ForChannels = true })
	sharedAgy := but(ready(Agy, "sharedagy"), func(s *AccountStatus) { s.Account.ForChannels = true })
	noOpus := ready(Claude, "noopus", window("5h", 10, 2), ofModel("weekly opus", 100, 48))
	full := blocked(ready(Codex, "full", window("5h", 100, 2)))
	nearly := ready(Codex, "nearly", window("5h", 95, 2))
	type all = []AccountStatus

	for name, test := range map[string]struct {
		all     all
		request Request
		want    string // the account and the model, or the code of the failure
	}{
		"the owner's order":                {all{claude, codex}, Request{}, "claude1 "},
		"passes those that cannot work":    {all{off, out, full, nearly, key}, Request{}, "key1 "},
		"just below the limit":             {all{ready(Codex, "a", window("5h", 94.9, 2)), claude}, Request{}, "a "},
		"nothing known of the quota":       {all{but(codex, func(s *AccountStatus) { s.Quota = driver.Quota{} }), claude}, Request{}, "codex1 "},
		"credits used up":                  {all{blocked(ready(Codex, "a", window("5h", 50, 2))), claude}, Request{}, "claude1 "},
		"a window that has begun again":    {all{blocked(ready(Codex, "a", window("5h", 100, -1), window("weekly", 40, 48))), claude}, Request{}, "a "},
		"one began again, another is full": {all{blocked(ready(Codex, "a", window("5h", 100, -1), window("weekly", 100, 48))), claude}, Request{}, "claude1 "},
		"a part of the budget is not all":  {all{ready(OpenCode, "a", window("budget", 100, 2)), claude}, Request{}, "a "},
		"nobody signed in":                 {all{off, out}, Request{}, driver.SignInNeeded},
		"no accounts":                      {nil, Request{}, driver.Unavailable},
		"all turned off":                   {all{off}, Request{}, driver.Unavailable},

		"a CLI":                             {all{claude, codex}, Request{CLI: Codex}, "codex1 "},
		"a CLI with nothing left":           {all{claude, full}, Request{CLI: Codex}, driver.QuotaUsedUp},
		"an unknown CLI":                    {all{claude}, Request{CLI: "gemini"}, "invalid_input"},
		"an account":                        {all{claude, codex}, Request{Account: "codex1"}, "codex1 "},
		"an account by its name":            {all{claude, codex}, Request{Account: "Codex1"}, "codex1 "},
		"an account of another CLI":         {all{claude, codex}, Request{Account: "codex1", CLI: Claude}, "invalid_input"},
		"no such account":                   {all{claude}, Request{Account: "x"}, "invalid_input"},
		"an account that is off":            {all{off, claude}, Request{Account: "off"}, driver.Unavailable},
		"an account that is signed out":     {all{out, claude}, Request{Account: "out"}, driver.SignInNeeded},
		"an account with nothing left":      {all{full, claude}, Request{Account: "full"}, driver.QuotaUsedUp},
		"an account with little left":       {all{nearly, claude}, Request{Account: "nearly"}, "nearly "},
		"an account that goes on for money": {all{ready(Claude, "a", window("5h", 100, 2)), codex}, Request{Account: "a"}, "a "},
		"but only if the owner says so":     {all{ready(Claude, "a", window("5h", 100, 2)), codex}, Request{}, "codex1 "},

		"a model":                           {all{codex, claude}, Request{Model: "sonnet"}, "claude1 sonnet"},
		"a model by its name":               {all{claude, codex}, Request{Model: "GPT-6.1-Astra"}, "codex1 gpt-6.1-astra"},
		"a model without its service":       {all{full, key}, Request{Model: "gpt-6.1-sol"}, "key1 openai/gpt-6.1-sol"},
		"a version of a Claude model":       {all{codex, claude}, Request{Model: "claude-opus-5-6"}, "claude1 claude-opus-5-6"},
		"a model of nobody":                 {all{codex, claude}, Request{Model: "x"}, driver.ModelUnavailable},
		"a model that the account has not":  {all{codex, claude}, Request{Account: "codex1", Model: "opus"}, driver.ModelUnavailable},
		"a model, before the list was read": {all{unread, claude}, Request{Model: "opus"}, "claude1 opus"},
		"a model and a CLI, before that":    {all{unread}, Request{CLI: Claude, Model: "opus"}, "unread opus"},

		"a full limit of the model":            {all{noOpus, codex}, Request{Model: "opus"}, driver.QuotaUsedUp},
		"a full limit of the version":          {all{noOpus, codex}, Request{Model: "claude-opus-5-6"}, driver.QuotaUsedUp},
		"a full limit of the default model":    {all{noOpus, codex}, Request{}, "codex1 "},
		"a full limit of another model":        {all{noOpus, codex}, Request{Model: "sonnet"}, "noopus sonnet"},
		"the account is named, the model full": {all{noOpus, codex}, Request{Account: "noopus", Model: "opus"}, driver.QuotaUsedUp},
		"a meter of one Codex model":           {all{ready(Codex, "a", ofModel("5h GPT-6.1-Astra", 100, 2)), claude}, Request{Model: "gpt-6.1-sol"}, "a gpt-6.1-sol"},
		"a meter of that Codex model":          {all{ready(Codex, "a", ofModel("5h GPT-6.1-Astra", 100, 2))}, Request{Model: "gpt-6.1-astra"}, driver.QuotaUsedUp},
		"a limit of no model":                  {all{ready(Claude, "a", ofModel("weekly oauth apps", 100, 2)), codex}, Request{}, "a "},
		"a full group of agy":                  {all{ready(Agy, "a", window("5h Gemini Models", 100, 2), window("5h Claude and GPT models", 10, 2)), codex}, Request{}, "codex1 "},
		"another group of agy":                 {all{ready(Agy, "a", window("5h Gemini Models", 100, 2), window("5h Claude and GPT models", 10, 2)), codex}, Request{Model: "claude-sonnet-5-6"}, "a claude-sonnet-5-6"},
		"a group of agy that has begun again":  {all{blocked(ready(Agy, "a", window("5h Gemini", 100, -1), window("5h Claude", 100, 2))), codex}, Request{}, "a "},

		"moving on":                      {all{codex, claude, agy}, Request{Tried: []string{"codex1", "claude1"}}, "agy1 "},
		"moving on within the CLI":       {all{codex, claude, ready(Codex, "codex2")}, Request{CLI: Codex, Tried: []string{"codex1"}}, "codex2 "},
		"moving on with the model":       {all{codex, claude, key}, Request{Model: "gpt-6.1-sol", Tried: []string{"codex1"}}, "key1 openai/gpt-6.1-sol"},
		"moving on from a named account": {all{codex, claude}, Request{Account: "codex1", Tried: []string{"codex1"}}, driver.QuotaUsedUp},
		"nowhere to go":                  {all{codex, claude}, Request{Tried: []string{"codex1", "claude1"}}, driver.QuotaUsedUp},

		"a channel":                           {all{codex, sharedAgy, shared}, Request{Channel: true}, "shared "},
		"the owner":                           {all{shared, codex}, Request{}, "codex1 "},
		"a channel names the owner's account": {all{codex, shared}, Request{Channel: true, Account: "codex1"}, "invalid_input"},
	} {
		t.Run(name, func(t *testing.T) {
			picked, err := pick(test.all, test.request, pickTime)
			got := picked.Account.ID + " " + picked.Model
			if err != nil {
				got = codeOf(err)
			}
			if got != test.want {
				t.Errorf("%q, want %q: %v", got, test.want, err)
			}
		})
	}
}

func TestWhyNothingWasPicked(t *testing.T) {
	full := blocked(ready(Codex, "full", window("5h", 100, 2), window("weekly", 100, 48)))
	sooner := blocked(ready(Claude, "sooner", window("5h", 100, 3)))
	secret := ready(Codex, "ownersown")
	refused := func(all []AccountStatus, r Request) *NoneUsable {
		t.Helper()
		_, err := pick(all, r, pickTime)
		var none *NoneUsable
		if !errors.As(err, &none) {
			t.Fatalf("%+v: %v", r, err)
		}
		return none
	}
	none := refused([]AccountStatus{full, sooner, ready(Agy, "free")}, Request{Account: "full"})
	same(t, "both windows must begin again", none.ResetsAt, pickTime.Add(48*time.Hour))
	same(t, "the other agents", len(none.Available), 1)
	same(t, "what people read", none.Failure.Message, `Codex "FULL" is used up until 2026-12-27 12:00 UTC. Available now: Antigravity "FREE".`)

	none = refused([]AccountStatus{full, sooner}, Request{})
	same(t, "the first account that comes back", none.ResetsAt, pickTime.Add(3*time.Hour))
	same(t, "the other agents, if there are none", len(none.Available), 0)

	none = refused([]AccountStatus{blocked(ready(Codex, "a", window("5h", 100, 0)))}, Request{})
	same(t, "a limit that does not say when", none.ResetsAt, time.Time{})

	none = refused([]AccountStatus{blocked(ready(OpenCode, "a", driver.Window{Name: "5h", UsedPercent: 100, ResetsAt: time.UnixMilli(0)}))}, Request{})
	same(t, "a time that cannot be", []any{none.Failure.Code, none.ResetsAt}, []any{driver.QuotaUsedUp, time.Time{}})

	none = refused([]AccountStatus{secret}, Request{Channel: true})
	if strings.Contains(none.Error(), "OWNERSOWN") || len(none.Available) != 0 {
		t.Errorf("a channel is told of the owner's accounts: %v", none)
	}
}

func TestPickingAsksAgainBeforeItGivesUp(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.known()
	eventually(t, "the models", func() bool { return len(p.status(id).Models) == 1 })
	picks := func(r Request) string {
		t.Helper()
		picked, err := p.accounts.Pick(t.Context(), r)
		if err != nil {
			return codeOf(err)
		}
		return picked.Account.ID
	}
	p.tells(id, true, driver.Window{Name: "5h", UsedPercent: 100, ResetsAt: time.Now().Add(time.Hour)})
	same(t, "with new news", picks(Request{}), driver.QuotaUsedUp)
	same(t, "reads", p.asked(id), 1)
	p.accounts.mu.Lock()
	p.accounts.states[id].quota.CheckedAt = time.Now().Add(-61 * time.Second)
	p.accounts.mu.Unlock()
	same(t, "with old news", picks(Request{}), id)
	same(t, "reads after that", p.asked(id), 2)

	p.accounts.Models.forget(id)
	same(t, "a model that no list has yet", picks(Request{Model: "first"}), id)
	same(t, "a model that is not there", picks(Request{Model: "x"}), driver.ModelUnavailable)
}

func TestAnAccountThatRanOut(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.known()
	eventually(t, "the models", func() bool { return len(p.status(id).Models) == 1 })
	later := time.Now().Add(time.Hour).UTC()
	code := func(r Request) string {
		_, err := p.accounts.Pick(t.Context(), r)
		return codeOf(err)
	}
	p.accounts.RanOut(id, "first", later)
	_, err := p.accounts.Pick(t.Context(), Request{Model: "first"})
	var none *NoneUsable
	if !errors.As(err, &none) || codeOf(err) != driver.QuotaUsedUp || !none.ResetsAt.Equal(later) {
		t.Errorf("the model that ran out: %v", err)
	}
	same(t, "the account, for another model", p.status(id).Quota.Blocked, false)

	p.accounts.RanOut(id, "", later)
	same(t, "the whole account", code(Request{}), driver.QuotaUsedUp)
	windows := slices.Clone(p.status(id).Quota.Windows)
	p.accounts.RanOut(id, "", later.Add(time.Hour))
	same(t, "what was known already", p.status(id).Quota.Windows, windows)
}

func TestClaudeDefaultRanOut(t *testing.T) {
	for _, asked := range []string{"", "default"} {
		t.Run("model="+asked, func(t *testing.T) {
			store, _ := openStore(t)
			account := ready(Claude, "claude").Account
			account.Login = &Login{Name: "Synthetic account"}
			_, err := store.Update(func(s *State) error {
				s.Accounts = []Account{account}
				return nil
			})
			must(t, err)
			models := NewModelLists(nil, Environments{})
			models.lists[account.ID] = copyModels(pickModels[Claude])
			a := &Accounts{AccountsOptions: AccountsOptions{Installs: &Installs{InstallOptions: InstallOptions{Store: store}}, Models: models},
				life: t.Context(), timing: slowly, states: map[string]*accountState{}}
			defer a.working.Wait()
			before := clock.Now()
			later := before.Add(time.Hour)
			a.RanOut(account.ID, asked, later)
			after := clock.Now()
			all, err := a.Status()
			must(t, err)
			same(t, "a model limit leaves the account usable", all[0].Quota.Blocked, false)
			if stamp := all[0].Quota.CheckedAt; stamp.Before(before) || stamp.After(after) {
				t.Errorf("exhaustion stamp %s is outside %s to %s", stamp, before, after)
			}
			for _, model := range []string{"", "default", "opus", "claude-opus-5-6"} {
				_, err := a.Pick(t.Context(), Request{Account: account.ID, Model: model})
				var none *NoneUsable
				if !errors.As(err, &none) || codeOf(err) != driver.QuotaUsedUp || !none.ResetsAt.Equal(later) {
					t.Errorf("model %q after default ran out: %v", model, err)
				}
			}
			picked, err := a.Pick(t.Context(), Request{Account: account.ID, Model: "sonnet"})
			must(t, err)
			same(t, "another model still works", picked.Model, "sonnet")
			_, err = pick(all, Request{Model: "opus"}, later)
			must(t, err)
		})
	}
}
