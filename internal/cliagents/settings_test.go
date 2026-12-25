package cliagents

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"kami/internal/cliagents/driver"
	"kami/internal/modelsettings"
	"kami/internal/testsupport/clifixture"
)

// init makes this program OpenCode when it was installed under that name.
func init() {
	if filepath.Base(os.Args[0]) != "opencode" {
		return
	}
	if slices.Contains(os.Args, "--version") {
		fmt.Println("2.6.7")
		os.Exit(0)
	}
	fmt.Fprintln(os.Stderr, clifixture.ServeOpenCode(filepath.Join(os.Getenv("XDG_DATA_HOME"), "opencode", "logins.json"), filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "opencode", "opencode.json")))
	os.Exit(86)
}

func (p *people) publishOpenCode() {
	p.t.Helper()
	path, err := os.Executable()
	must(p.t, err)
	program, err := os.ReadFile(path)
	must(p.t, err)
	spec, _ := SpecOf(OpenCode)
	p.registry.Answer(spec.Latest, map[string]any{"distribution": "npm", "version": "2.6.7", "metadata": map[string]string{"package": spec.Package}})
	part, _, _ := strings.Cut(spec.parts[runtime.GOARCH], "/{version}")
	p.registry.Publish(part, "2.6.7", map[string]clifixture.File{"bin/opencode": {Program: true, Content: string(program)}})
	p.installs.checks[OpenCode] = func(context.Context, driver.Environment) error { return nil }
}

func catalog(endpoints map[string]modelsettings.Endpoint) modelsettings.Catalog {
	return modelsettings.Catalog{DefaultEndpointID: "one", Endpoints: endpoints}
}

func TestTheKeysOfTheModelSettings(t *testing.T) {
	keys, settings := fromCatalog(catalog(map[string]modelsettings.Endpoint{
		"another": {Name: "Second key", BaseURL: "https://api.openai.com/v1/", APIKey: "k2", Models: []string{"m2"}},
		"one":     {BaseURL: "https://api.openai.com/v1", APIKey: "k1", Models: []string{"m1", "m1b"}},
		"own":     {Name: "Mine", BaseURL: "http://192.168.1.5:8080/v1", APIKey: "k3", Protocol: modelsettings.AnthropicMessages, Models: []string{"org/m3"}},
		"plan":    {AuthType: modelsettings.OAuthAuth, BaseURL: "https://api.openai.com/v1", Models: []string{"m4"}},
		"no key":  {BaseURL: "https://api.anthropic.com/v1", Models: []string{"m5"}},
	}))
	same(t, "keys", keys, []driver.OpenCodeKey{{Service: "openai", Key: "k1"}})
	data, err := json.Marshal(settings)
	must(t, err)
	same(t, "settings", string(data), `{"model":"openai/m1","providers":{`+
		`"kami-another":{"name":"Second key","package":"@ai-sdk/openai","settings":{"apiKey":"k2","baseURL":"https://api.openai.com/v1"},"models":{"m2":{}}},`+
		`"kami-own":{"name":"Mine","package":"@ai-sdk/anthropic","settings":{"apiKey":"k3","baseURL":"http://192.168.1.5:8080/v1"},"models":{"org/m3":{}}},`+
		`"openai":{"models":{"m1":{},"m1b":{}}}}}`)
}

func TestWhoHasOnlyAKeyHasAnAgent(t *testing.T) {
	p := newPeople(t, slowly)
	use := func(c modelsettings.Catalog) {
		t.Helper()
		must(t, p.accounts.UseModelSettings(t.Context(), c))
	}
	use(catalog(nil))
	same(t, "accounts without a key", len(p.saved()), 0)

	p.publishOpenCode()
	one := modelsettings.Endpoint{BaseURL: "https://api.openai.com/v1", APIKey: "k1", Models: []string{"m1"}}
	use(catalog(map[string]modelsettings.Endpoint{"one": one}))
	account := p.saved()[0]
	same(t, "source and name", []string{string(account.Source), account.Name}, []string{"kami-settings", SettingsAccount})
	names := func() (all []string) {
		for _, model := range p.status(account.ID).Models {
			all = append(all, model.ID)
		}
		return all
	}
	same(t, "models", names(), []string{"openai/m1"})
	same(t, "signed in", p.status(account.ID).SignedIn, true)
	if quota, err := p.accounts.Quota(t.Context(), account.ID); err != nil || quota.Known {
		t.Errorf("a quota for a key: %+v %v", quota, err)
	}
	logins := func() string {
		data, _ := os.ReadFile(filepath.Join(p.folders.Account(account), ".local/share/opencode/logins.json"))
		return string(data)
	}
	same(t, "keys", strings.Count(logins(), `"k1"`), 1)

	before := logins()
	use(catalog(map[string]modelsettings.Endpoint{"one": one})) // as at every start of the Host
	same(t, "logins after the same settings", logins(), before)

	// A subscription is used before a key that costs money.
	p.signedIn("", "a@example.com")
	same(t, "the first account", p.saved()[0].CLI, Codex)
	if _, err := p.accounts.SignIn(SignInRequest{Account: account.ID}); err == nil {
		t.Error("the account of the settings can be signed in by hand")
	}

	one.APIKey = "k2"
	use(catalog(map[string]modelsettings.Endpoint{"one": one, "own": {Name: "Mine", BaseURL: "https://models.example/v1", APIKey: "k3", Models: []string{"m3"}}}))
	same(t, "accounts", len(p.saved()), 2)
	same(t, "models after a change", names(), []string{"kami-own/m3", "openai/m1"})
	if strings.Contains(logins(), "k1") || !strings.Contains(logins(), "k2") {
		t.Errorf("logins after a change: %s", logins())
	}

	use(catalog(nil))
	same(t, "signed in without a key", p.status(account.ID).SignedIn, false)
	same(t, "logins without a key", logins(), "[]")
	if data, err := os.ReadFile(filepath.Join(p.folders.Account(account), ".config/opencode/opencode.json")); err != nil || strings.Contains(string(data), "k3") {
		t.Errorf("settings without a key: %s %v", data, err)
	}
	use(catalog(map[string]modelsettings.Endpoint{"one": one}))
	same(t, "the same account again", p.status(account.ID).SignedIn, true)
}

// TestRealOpenCodeWithTheModelSettings needs KAMI_REAL_OPENCODE, the path of the program.
// The keys are invented and no model is called.
func TestRealOpenCodeWithTheModelSettings(t *testing.T) {
	program := os.Getenv("KAMI_REAL_OPENCODE")
	if program == "" {
		t.Skip("KAMI_REAL_OPENCODE names no program")
	}
	folder := t.TempDir()
	env := driver.Environment{Binary: program, Private: folder, Files: t.TempDir(), Programs: clifixture.Unconfined{}, Variables: []string{
		"PATH=/usr/bin:/bin", "HOME=" + folder, "XDG_CONFIG_HOME=" + folder + "/.config", "XDG_DATA_HOME=" + folder + "/.local/share", "XDG_STATE_HOME=" + folder + "/.local/state",
		"XDG_CACHE_HOME=" + folder + "/.cache", "OPENCODE_DISABLE_AUTOUPDATE=1", "OPENCODE_SERVER_PASSWORD=p", driver.SessionVariable + "=settings-test"}}
	keys, settings := fromCatalog(catalog(map[string]modelsettings.Endpoint{
		"one": {BaseURL: "https://api.openai.com/v1", APIKey: "invented", Models: []string{"a-model-of-tomorrow"}},
		"own": {Name: "Mine", BaseURL: "http://127.0.0.1:9/v1", APIKey: "invented", Models: []string{"org/mine"}},
	}))
	content, err := json.Marshal(settings)
	must(t, err)
	must(t, driver.SetOpenCodeKeys(t.Context(), env, keys))
	must(t, writeOpenCodeSettings(env, content))
	models, err := driver.OpenCode{}.Models(t.Context(), env)
	must(t, err)
	for id, usual := range map[string]bool{"openai/a-model-of-tomorrow": true, "kami-own/org/mine": false} {
		if !slices.ContainsFunc(models, func(m driver.Model) bool { return m.ID == id && m.Default == usual }) {
			t.Errorf("%s (default %v) is not among the %d models", id, usual, len(models))
		}
	}
}
