package plugins

import (
	"context"
	"fmt"
	"kami/plugin"
	"sync"
	"time"
)

// BeginInstallation reports one installation state for HTTP and startup work alike.
// It is independent of durable account records and of Cordis instance lifetimes.
func (m *Manager) BeginInstallation(id, name string) func(error) {
	m.mu.Lock()
	if m.preparation == nil {
		m.preparation = make(map[string]plugin.Instance)
	}
	m.preparation[name] = plugin.Instance{ID: id, Package: name, State: "installing"}
	m.mu.Unlock()
	m.changed()
	var once sync.Once
	return func(err error) {
		once.Do(func() {
			m.mu.Lock()
			delete(m.preparation, name)
			m.mu.Unlock()
			m.report(err)
		})
	}
}

func (m *Manager) SettingsChanged() { m.changed() }

func (m *Manager) CheckPackage(ctx context.Context, name, version string) (plugin.PackageInfo, error) {
	ctx, leave, err := m.enter(ctx)
	if err != nil {
		return plugin.PackageInfo{}, err
	}
	defer leave()
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	info, err := m.packages().Check(checkCtx, name)
	if err == nil && (info.Name != name || (version != "" && info.Version != version)) {
		err = fmt.Errorf("installed plugin package does not match %s %s", name, version)
	}
	return info, err
}

// InstallPackage uses the existing package manager, but never activates the target
// or writes an account record before the package and local dependencies pass.
func (m *Manager) InstallPackage(ctx context.Context, name string, wanted plugin.RuntimePackage) (plugin.PackageInfo, error) {
	ctx, leave, err := m.enter(ctx)
	if err != nil {
		return plugin.PackageInfo{}, err
	}
	defer leave()
	if err = m.stopRuntime(); err != nil {
		return plugin.PackageInfo{}, err
	}
	values, err := m.packageCredentials(wanted.Source)
	if err != nil {
		return plugin.PackageInfo{}, err
	}
	info, err := m.packages().Inspect(ctx, name, wanted.Source, values)
	if err != nil {
		return info, err
	}
	if info.Name != name || info.Version != wanted.Version || info.API != "1" {
		return info, failure("INCOMPATIBLE_PLUGIN", "The selected plugin package is incompatible")
	}
	if _, err = m.packages().InstallFresh(ctx, name, wanted.Source, values, wanted.Builds...); err != nil {
		return info, err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	info, err = m.packages().Check(checkCtx, name)
	if err == nil && info.Version != wanted.Version {
		err = failure("INVALID_PACKAGE", "Installed plugin version differs from the selected release")
	}
	return info, err
}

func (m *Manager) Suspend(ctx context.Context) error {
	_, leave, err := m.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	return m.stopRuntime()
}

// ApplyPrepared only activates already checked packages. It cannot reinstall an
// invalidated package as a side effect of a status change or disabling a sibling.
func (m *Manager) ApplyPrepared(ctx context.Context, settings plugin.RuntimeSettings) (Status, error) {
	if err := settings.Validate(); err != nil {
		return Status{}, err
	}
	ctx, leave, err := m.enter(ctx)
	if err != nil {
		return Status{}, err
	}
	defer leave()
	// A failed Cordis instance can retain the same enabled selection. An explicit
	// retry must reload it even when no package files or settings have changed.
	m.mu.RLock()
	runtime := m.runtime
	m.mu.RUnlock()
	restart := false
	if runtime != nil {
		var rows []plugin.Instance
		if !runtime.Alive() || runtime.peer.call(ctx, "runtime.inspect", nil, &rows) != nil {
			restart = true
		} else {
			for _, row := range rows {
				for _, wanted := range settings.Instances {
					if row.ID == wanted.ID && wanted.Enabled && row.State == "failed" {
						restart = true
					}
				}
			}
		}
	}
	return m.apply(ctx, settings.Clone(), restart, "", false)
}

func (m *Manager) InstalledPackages(ctx context.Context) ([]plugin.PackageInfo, error) {
	return m.packages().List(ctx)
}
