package cliagents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"kami/harness/clock"
	"kami/internal/cliagents/driver"
	"kami/internal/modelsettings"
)

// SettingsAccount is the name of the account that has the keys of the model settings.
const SettingsAccount = "From your model settings"

// services are the addresses that OpenCode knows by a name of its own. It then also knows
// what each model can do and costs. All others are written into its settings.
var services = map[string]string{
	"https://api.openai.com/v1": "openai", "https://api.anthropic.com/v1": "anthropic", "https://openrouter.ai/api/v1": "openrouter",
	"https://api.deepseek.com": "deepseek", "https://api.deepseek.com/v1": "deepseek", "https://api.mistral.ai/v1": "mistral",
	"https://api.x.ai/v1": "xai", "https://api.groq.com/openai/v1": "groq",
}

// packages speak the protocols of Kami's model settings, in the words of OpenCode.
var packages = map[string]string{modelsettings.Responses: "@ai-sdk/openai", modelsettings.AnthropicMessages: "@ai-sdk/anthropic"}

type openCodeProvider struct {
	Name     string              `json:"name,omitempty"`
	Package  string              `json:"package,omitempty"`
	Settings map[string]string   `json:"settings,omitempty"`
	Models   map[string]struct{} `json:"models"`
}

type openCodeSettings struct {
	Model     string                      `json:"model,omitempty"` // or OpenCode would choose one, also of another provider
	Providers map[string]openCodeProvider `json:"providers"`
}

// fromCatalog divides the endpoints with an API key into keys for services that OpenCode
// knows and providers for its settings. A second key for the same service is a provider.
func fromCatalog(catalog modelsettings.Catalog) (keys []driver.OpenCodeKey, settings openCodeSettings) {
	settings.Providers = map[string]openCodeProvider{}
	ids := slices.Sorted(maps.Keys(catalog.Endpoints))
	slices.SortStableFunc(ids, func(a, b string) int { // the default first, so that it gets the service's name
		if a == catalog.DefaultEndpointID {
			return -1
		}
		if b == catalog.DefaultEndpointID {
			return 1
		}
		return 0
	})
	for _, id := range ids {
		endpoint := catalog.Endpoints[id]
		if modelsettings.NormalizeAuthType(endpoint.AuthType) != modelsettings.APIKeyAuth || endpoint.APIKey == "" || endpoint.BaseURL == "" {
			continue
		}
		base := strings.TrimRight(endpoint.BaseURL, "/")
		provider := openCodeProvider{Models: map[string]struct{}{}}
		for _, model := range endpoint.Models {
			provider.Models[model] = struct{}{}
		}
		name := services[base]
		if _, taken := settings.Providers[name]; name != "" && !taken {
			keys = append(keys, driver.OpenCodeKey{Service: name, Key: endpoint.APIKey})
		} else {
			name = "kami-" + id
			provider.Name, provider.Package = endpoint.Name, packages[modelsettings.NormalizeProtocol(endpoint.Protocol)]
			provider.Settings = map[string]string{"baseURL": base, "apiKey": endpoint.APIKey}
		}
		settings.Providers[name] = provider
		if id == catalog.DefaultEndpointID && len(endpoint.Models) > 0 {
			settings.Model = name + "/" + endpoint.Models[0]
		}
	}
	return keys, settings
}

// NotInstalled means that there is no CLI to work with yet. The update loop goes on trying,
// with pauses that suit a large download, and says agent.install.completed.
type NotInstalled struct{ error }

func (n NotInstalled) Unwrap() error { return n.error }

// UseModelSettings gives OpenCode the API keys saved in Kami's model settings, in an
// account of their own, so that whoever has only a key has a working agent too. Call it
// at the start of the Host and whenever the settings change. When the last key has gone,
// the account stays with its conversations, signed out.
func (a *Accounts) UseModelSettings(ctx context.Context, catalog modelsettings.Catalog) error {
	keys, settings := fromCatalog(catalog)
	content, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	all, err := json.Marshal([]any{keys, settings})
	if err != nil {
		return err
	}
	digest := sha256.Sum256(all)
	key, none := hex.EncodeToString(digest[:]), len(settings.Providers) == 0

	saved, err := a.Installs.Store.Read()
	if err != nil {
		return err
	}
	ours := func(account Account) bool { return account.Source == KamiSettings }
	if none && !slices.ContainsFunc(saved.Accounts, ours) {
		return nil
	}
	var account Account
	if _, err := a.Installs.Store.Update(func(s *State) error {
		at := slices.IndexFunc(s.Accounts, ours)
		if at < 0 {
			account = NewAccount(OpenCode, SettingsAccount, KamiSettings)
			s.add(account)
			return nil
		}
		account = s.Accounts[at]
		return nil
	}); err != nil {
		return err
	}
	leave, err := a.enter(ctx, account.ID)
	if err != nil {
		return err
	}
	defer leave()
	if account, err = a.account(account.ID); err != nil {
		return err
	}
	if account.Login != nil && account.Login.Keys[""] == key && account.Login.Out == none {
		return nil
	}
	if _, err := a.Installs.Install(ctx, OpenCode); err != nil {
		return NotInstalled{err}
	}
	if err := borrow(a.Installs, a.Environments, account, "settings", func(env driver.Environment, _ *Use) error {
		ctx, cancel := context.WithTimeout(ctx, 2*askTime)
		defer cancel()
		// The keys first. Settings without their keys would offer models that fail.
		if err := driver.SetOpenCodeKeys(ctx, env, keys); err != nil {
			return err
		}
		return writeOpenCodeSettings(env, content)
	}); err != nil {
		return err
	}
	if _, err := a.Installs.Store.Update(func(s *State) error {
		return s.change(account.ID, func(saved *Account) {
			saved.Login = &Login{At: clock.Now().UTC(), Keys: map[string]string{"": key}, Out: none}
		})
	}); err != nil {
		return err
	}
	a.mu.Lock()
	a.loginChangedLocked(account.ID)
	a.mu.Unlock()
	if none {
		a.Models.forget(account.ID)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.tellLocked("agent.account.signed_out", AccountEvent{account.CLI, account.ID})
		return nil
	}
	a.refreshModels(account)
	return nil
}

// writeOpenCodeSettings replaces the file as a whole: the account is Kami's own.
func writeOpenCodeSettings(env driver.Environment, content []byte) error {
	root, err := os.OpenRoot(env.Private)
	if err != nil {
		return err
	}
	defer root.Close()
	const name = ".config/opencode/opencode.json"
	if err := makeFolder(root, path.Dir(name)); err != nil {
		return err
	}
	const next = name + ".new"
	if err := root.WriteFile(next, append(content, '\n'), 0o600); err != nil {
		return err
	}
	return root.Rename(next, name)
}
