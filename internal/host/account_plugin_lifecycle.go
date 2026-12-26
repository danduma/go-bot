package host

import (
	"context"
	"errors"
	"kami/extensions/catalog"
	"kami/internal/accountsettings"
	"kami/plugin"
	"net/http"
	"sort"
	"time"
)

func (m *hostPluginSettings) writePlugins(ctx context.Context, settings plugin.Settings) error {
	if err := m.store.Update(ctx, func(d *accountsettings.Data) error { d.Plugins = settings.Clone(); return nil }); err != nil {
		return err
	}
	m.runtime.SettingsChanged()
	return nil
}

func (m *hostPluginSettings) forget(ctx context.Context, name string) error {
	settings := m.store.Snapshot().Plugins.Clone()
	delete(settings.Packages, name)
	return m.writePlugins(ctx, settings)
}

func (m *hostPluginSettings) invalidate(ctx context.Context, name string) error {
	if err := m.runtime.Suspend(ctx); err != nil {
		return err
	}
	return m.forget(ctx, name)
}

func (m *hostPluginSettings) applySaved(ctx context.Context) error {
	return m.applySettings(ctx, m.store.Snapshot().Plugins)
}

func (m *hostPluginSettings) applySettings(ctx context.Context, settings plugin.Settings) error {
	resolved, err := m.resolvePlugins(ctx, settings)
	if err != nil {
		return err
	}
	_, err = m.runtime.ApplyPrepared(ctx, resolved)
	return err
}

// Only this operation's temporary argument remembers enablement after invalidation.
// A failed attempt leaves no record, so a later Host restore cannot retry it.
func (m *hostPluginSettings) installLatest(ctx context.Context, name, id string, enabled bool) (err error) {
	done := m.runtime.BeginInstallation(id, name)
	defer func() { done(err) }()
	fail := func(cause error) error {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return errors.Join(cause, m.runtime.Suspend(cleanup), m.forget(cleanup, name))
	}
	entries, err := m.marketEntries(ctx)
	if err != nil {
		return fail(err)
	}
	var selected *catalog.Entry
	for _, entry := range catalog.Latest(entries) {
		if entry.ID == id && entry.Package == name {
			value := entry
			selected = &value
			break
		}
	}
	if selected == nil {
		return fail(errors.New("plugin_not_in_catalog"))
	}
	wanted := plugin.RuntimePackage{Version: selected.Version, CatalogID: selected.ID, Source: selected.Source, Builds: selected.Builds}
	if _, err = m.runtime.InstallPackage(ctx, name, wanted); err != nil {
		return fail(err)
	}
	settings := m.store.Snapshot().Plugins.Clone()
	settings.Packages[name] = plugin.PackageSelection{CatalogID: id, Version: selected.Version, Enabled: enabled}
	return m.writePlugins(ctx, settings)
}

// restoreInstalled starts the plugins that are already on disk, which needs no
// catalog. It reports whether restore has nothing left to do.
func (m *hostPluginSettings) restoreInstalled(ctx context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	settings := m.store.Snapshot().Plugins.Clone()
	saved := len(settings.Packages)
	for name, selection := range settings.Packages {
		if _, err := m.runtime.CheckPackage(ctx, name, selection.Version); err != nil {
			delete(settings.Packages, name)
		}
	}
	if len(settings.Packages) == 0 {
		return saved == 0, nil
	}
	err := m.applySettings(ctx, settings)
	return err == nil && len(settings.Packages) == saved, err
}

func (m *hostPluginSettings) restore(ctx context.Context, bootstrap ...bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var failures []error
	unrepaired := []string{}
	if len(bootstrap) > 0 && bootstrap[0] {
		entries, err := m.marketEntries(ctx)
		if err != nil {
			return err
		}
		for _, entry := range catalog.Latest(entries) {
			if entry.DefaultEnabled {
				if err := m.installLatest(ctx, entry.Package, entry.ID, true); err != nil {
					failures = append(failures, err)
				}
			}
		}
	} else {
		snapshot := m.store.Snapshot().Plugins.Clone()
		names := make([]string, 0, len(snapshot.Packages))
		for name := range snapshot.Packages {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			saved := snapshot.Packages[name]
			if _, err := m.runtime.CheckPackage(ctx, name, saved.Version); err == nil {
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Without the catalog the repair cannot succeed: keep the record.
			if _, err := m.marketEntries(ctx); err != nil {
				failures = append(failures, err)
				unrepaired = append(unrepaired, name)
				continue
			}
			if err := m.invalidate(ctx, name); err != nil {
				failures = append(failures, err)
				continue
			}
			if err := m.installLatest(ctx, name, saved.CatalogID, saved.Enabled); err != nil {
				failures = append(failures, err)
			}
		}
	}
	settings := m.store.Snapshot().Plugins.Clone()
	for _, name := range unrepaired {
		delete(settings.Packages, name)
	}
	failures = append(failures, m.applySettings(ctx, settings))
	return errors.Join(failures...)
}

func (m *hostPluginSettings) pluginReply(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		settingsJSON(w, http.StatusBadGateway, map[string]any{"error": "plugin_operation_failed", "message": m.runtime.RedactError(err), "view": m.pluginView(r.Context(), m.store.Snapshot().Plugins)})
		return
	}
	settingsJSON(w, http.StatusOK, m.pluginView(r.Context(), m.store.Snapshot().Plugins))
}
