package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"kami/extensions/catalog"
	"kami/internal/accountsettings"
	"kami/internal/assets"
	"kami/internal/plugins"
	"kami/plugin"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	settingsSavedHostApplyFailed = "settings_saved_host_apply_failed"
	pluginCatalogUnavailable     = "plugin_catalog_unavailable"
)

type hostPluginSettings struct {
	store      *accountsettings.Store
	runtime    *plugins.Manager
	market     *catalog.Remote
	mu         sync.Mutex
	entries    []catalog.Entry
	assets     *assets.Cache
	assetsOnce sync.Once
}

func (m *hostPluginSettings) marketEntries(ctx context.Context) ([]catalog.Entry, error) {
	if m.entries != nil {
		return append([]catalog.Entry{}, m.entries...), nil
	}
	return m.market.Entries(ctx)
}

// Resolve the saved selection against reviewed releases; account.json stores
// neither installation sources nor Cordis runtime configuration.
func (m *hostPluginSettings) resolvePlugins(ctx context.Context, settings plugin.Settings) (plugin.RuntimeSettings, error) {
	resolved := plugin.RuntimeSettings{Packages: map[string]plugin.RuntimePackage{}, Instances: []plugin.InstanceConfig{}}
	if len(settings.Packages) == 0 {
		return resolved, nil
	}
	var installed []plugin.PackageInfo
	if m.runtime != nil {
		var listErr error
		installed, listErr = m.runtime.InstalledPackages(ctx)
		if listErr != nil {
			return resolved, listErr
		}
	}
	actual := map[string]plugin.PackageInfo{}
	for _, info := range installed {
		actual[info.Name] = info
	}
	entries, marketErr := m.marketEntries(ctx)
	latest := catalog.Latest(entries)
	for name, selection := range settings.Packages {
		var release *catalog.Entry
		for i := range latest {
			if latest[i].ID == selection.CatalogID && latest[i].Package == name {
				release = &latest[i]
				break
			}
		}
		info := actual[name]
		if info.Present {
			// Healthy installed code keeps running when the market changes. Its
			// local package manifest already owns the source; no old catalog lookup.
			wanted := plugin.RuntimePackage{Version: info.Version, CatalogID: selection.CatalogID, Source: info.Source}
			if release != nil {
				wanted.Builds = release.Builds
			}
			resolved.Packages[name] = wanted
		} else if release != nil {
			resolved.Packages[name] = plugin.RuntimePackage{Version: release.Version, CatalogID: release.ID, Source: release.Source, Builds: release.Builds}
		} else if ctx.Err() != nil {
			return resolved, ctx.Err()
		} else if marketErr != nil {
			// Its files are gone and only the catalog knows its source. It stays
			// selected, and must not stop changes to the plugins that are here.
			continue
		} else {
			return resolved, errors.New("selected_plugin_release_unavailable")
		}
		resolved.Instances = append(resolved.Instances, plugin.InstanceConfig{ID: selection.CatalogID, Package: name, Enabled: selection.Enabled})
	}

	sort.Slice(resolved.Instances, func(i, j int) bool { return resolved.Instances[i].ID < resolved.Instances[j].ID })
	return resolved, nil
}

func (m *hostPluginSettings) pluginView(ctx context.Context, settings plugin.Settings) plugin.View {
	status := plugin.Status{Runtime: "unavailable", Packages: []plugin.PackageInfo{}, Instances: []plugin.Instance{}}
	if m.runtime != nil {
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var err error
		status, err = m.runtime.Status(readCtx)
		if err != nil {
			status.Runtime = "unavailable"
			status.Error = "host_plugins_unavailable"
		}
	}
	settings = m.store.Snapshot().Plugins.Clone()
	rows := status.Instances[:0]
	for _, row := range status.Instances {
		if _, exists := settings.Packages[row.Package]; exists || row.State == "installing" {
			rows = append(rows, row)
		}
	}
	status.Instances = rows
	packages := status.Packages[:0]
	for _, info := range status.Packages {
		if _, exists := settings.Packages[info.Name]; exists {
			packages = append(packages, info)
		}
	}
	status.Packages = packages
	releases, marketErr := m.marketEntries(ctx)
	entries := make([]plugin.CatalogEntry, 0, len(releases))
	for _, entry := range catalog.Latest(releases) {
		display := entry.CatalogEntry
		display.Tutorials = append([]plugin.Tutorial{}, entry.Tutorials...)
		entries = append(entries, display)
		for i := range status.Packages {
			actual := &status.Packages[i]
			if actual.Name == entry.Package && actual.Present {
				actual.AvailableVersion = plugin.NewerVersion(actual.Version, entry.Version)
			}
		}
	}
	view := plugin.View{Catalog: entries, Settings: settings.Clone(), Status: status}
	if marketErr != nil {
		view.CatalogError = pluginCatalogUnavailable
	}
	return view
}

func (m *hostPluginSettings) savePlugins(w http.ResponseWriter, r *http.Request, settings plugin.Settings, operation, name string) {
	if err := settings.Validate(); err != nil {
		settingsError(w, 400, err.Error())
		return
	}
	resolved, err := m.resolvePlugins(r.Context(), settings)
	if err == nil {
		if operation == "/packages/remove" {
			_, err = m.runtime.Remove(r.Context(), name, resolved)
		} else {
			_, err = m.runtime.ApplyPrepared(r.Context(), resolved)
		}
	}
	if err == nil {
		err = m.writePlugins(r.Context(), settings)
	}
	m.pluginReply(w, r, err)
}

func (m *hostPluginSettings) pluginsHTTP(w http.ResponseWriter, r *http.Request) {
	releases, marketErr := m.marketEntries(r.Context())
	// Installing and updating need the catalog. Installed plugins are managed
	// from local state, and the view reports the missing catalog itself, even
	// when nothing is installed.
	if marketErr != nil && r.Method == http.MethodPost {
		settingsError(w, 503, pluginCatalogUnavailable)
		return
	}

	if r.Method != http.MethodGet {
		// A change that has started finishes even if the browser leaves.
		r = r.WithContext(context.WithoutCancel(r.Context()))
		if path, ok := strings.CutPrefix(r.URL.EscapedPath(), plugin.SettingsPath+"/packages/"); ok {
			if name, err := url.PathUnescape(strings.TrimSuffix(path, "/update")); err == nil {
				m.runtime.InterruptActivation(r.Context(), name)
			}
		}
		lock := &m.mu
		lock.Lock()
		defer lock.Unlock()
	}
	settings := m.store.Snapshot().Plugins.Clone()

	suffix := strings.TrimPrefix(r.URL.EscapedPath(), plugin.SettingsPath)
	if r.Method == http.MethodGet && suffix == "" {
		settingsJSON(w, 200, m.pluginView(r.Context(), settings))
		return
	}
	decode := func(value any) bool {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		d.DisallowUnknownFields()
		if d.Decode(value) != nil || !errors.Is(d.Decode(new(any)), io.EOF) {
			settingsError(w, 400, "invalid_plugin_request")
			return false
		}
		return true
	}
	// Clients choose reviewed packages and enabled state only.
	if r.Method == http.MethodPost && (suffix == "/packages" || (strings.HasPrefix(suffix, "/packages/") && strings.HasSuffix(suffix, "/update"))) {
		var input struct {
			PluginID string `json:"pluginId"`
		}
		if !decode(&input) {
			return
		}
		var release *catalog.Entry
		latest := catalog.Latest(releases)
		for i := range latest {
			if latest[i].ID == input.PluginID {
				release = &latest[i]
				break
			}
		}
		if release == nil {
			settingsError(w, 404, "plugin_not_in_catalog")
			return
		}
		updating := suffix != "/packages"
		installed, exists := settings.Packages[release.Package]
		if updating {
			name, err := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(suffix, "/packages/"), "/update"))
			if err != nil || name != release.Package || !exists || installed.CatalogID != release.ID {
				settingsError(w, 404, "installed_plugin_not_found")
				return
			}
		} else if exists {
			settingsError(w, 409, "plugin_package_already_installed")
			return
		}
		err := m.installLatest(r.Context(), release.Package, release.ID, installed.Enabled)
		err = errors.Join(err, m.applySaved(r.Context()))
		m.pluginReply(w, r, err)
		return
	}
	if r.Method == http.MethodPut && strings.HasPrefix(suffix, "/packages/") {
		name, err := url.PathUnescape(strings.TrimPrefix(suffix, "/packages/"))
		selection, exists := settings.Packages[name]
		if err != nil || !exists {
			http.NotFound(w, r)
			return
		}
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if !decode(&input) {
			return
		}
		if input.Enabled == nil {
			settingsError(w, 400, "enabled_is_required")
			return
		}
		if *input.Enabled {
			if _, err := m.runtime.CheckPackage(r.Context(), name, selection.Version); err != nil {
				if r.Context().Err() != nil {
					m.pluginReply(w, r, r.Context().Err())
					return
				}
				// A repair fetches the package again. Without the catalog it cannot
				// succeed, so keep the selection for a later try.
				if _, err = m.marketEntries(r.Context()); err != nil {
					settingsError(w, 503, pluginCatalogUnavailable)
					return
				}
				if err = m.invalidate(r.Context(), name); err == nil {
					err = m.installLatest(r.Context(), name, selection.CatalogID, true)
				}
				err = errors.Join(err, m.applySaved(r.Context()))
				m.pluginReply(w, r, err)
				return
			}
		}
		selection.Enabled = *input.Enabled
		settings.Packages[name] = selection
		m.savePlugins(w, r, settings, "", "")
		return
	}
	if r.Method == http.MethodDelete && strings.HasPrefix(suffix, "/packages/") {
		name, err := url.PathUnescape(strings.TrimPrefix(suffix, "/packages/"))
		if err != nil || !plugin.ValidPackageName(name) {
			settingsError(w, 400, "invalid_package_name")
			return
		}
		if _, ok := settings.Packages[name]; !ok {
			http.NotFound(w, r)
			return
		}
		delete(settings.Packages, name)
		m.savePlugins(w, r, settings, "/packages/remove", name)
		return
	}
	http.NotFound(w, r)
}

func (m *hostPluginSettings) restartPluginsHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	r = r.WithContext(context.WithoutCancel(r.Context()))
	m.runtime.InterruptActivation(r.Context(), "")
	if err := m.restore(r.Context()); err != nil {
		m.pluginReply(w, r, err)
		return
	}
	lock := &m.mu
	lock.Lock()
	defer lock.Unlock()

	resolved, err := m.resolvePlugins(r.Context(), m.store.Snapshot().Plugins)
	if err != nil {
		settingsError(w, 422, err.Error())
		return
	}
	// Restart applies the saved selection itself, recovering a failed runtime.
	if _, err := m.runtime.RestartWithSettings(r.Context(), resolved); err != nil {
		settingsError(w, 502, m.runtime.RedactError(err))
		return
	}

	settingsJSON(w, http.StatusOK, m.pluginView(r.Context(), m.store.Snapshot().Plugins))
}
