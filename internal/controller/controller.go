// Package controller manages account Hosts and proxies the public HTTP API.
package controller

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/google/uuid"
	"kami/extensions/catalog"
	appapi "kami/internal/appmarket/protocol"
	"kami/internal/config"
	dock "kami/providers/runtime/docker"
	cloud "kami/providers/runtime/eci"
	"kami/runtime"
	"kami/thirdparty/aliyun"
)

const (
	running = "running"
	stopped = "stopped"
)

var userName = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,63}$")
var errInvalidAccount = errors.New("use 1–64 lowercase letters, digits, hyphens or underscores; start with a letter or digit")
var errHostUnavailable = errors.New("Host is unavailable; open the account to start it")

type Manager struct {
	Config config.Config
	Driver runtime.Driver
	Store  AccountStore
	Client *http.Client

	AllowedOrigins   []string // Other browser origins that may use the API.
	accountLocks     accountLocks
	containerized    bool
	PluginCatalogURL string
	AppCatalogURL    string
}

func InContainer() bool { return os.Getenv("CONTROLLER_CONTAINER") == "1" }

func Driver(c config.Config) (runtime.Driver, error) {
	factories := runtime.RegistryDrivers{"docker": func() (runtime.Driver, error) {
		driver := dock.New()
		if InContainer() {
			driver.PublishedHost = "host.docker.internal"
		}
		return driver, nil
	}, "eci": func() (runtime.Driver, error) {
		client, err := aliyun.NewECI(c.Runtime.ECI.Region, aliyun.Credentials{AccessKeyID: c.Cloud.Aliyun.Credentials.AccessKeyID, AccessKeySecret: c.Cloud.Aliyun.Credentials.AccessKeySecret})
		return &cloud.Driver{Client: client}, err
	}}
	factory, ok := factories[c.Runtime.Provider]
	if !ok {
		return nil, errors.New("unknown runtime provider")
	}
	return factory()
}

func New(c config.Config, driver runtime.Driver, store AccountStore) *Manager {
	return &Manager{
		Config: c, Driver: driver, Store: store,
		containerized:    InContainer(),
		PluginCatalogURL: catalog.DefaultURL,
		AppCatalogURL:    appapi.DefaultURL,
		Client:           &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// CreateAccount creates an account that nobody can sign in to until it has a
// password. See SetPassword.
func (m *Manager) CreateAccount(ctx context.Context, id string) error {
	if !userName.MatchString(id) {
		return errInvalidAccount
	}
	return m.Store.Create(ctx, id, Account{DesiredState: stopped})
}

func (m *Manager) spec(id string, record Account) runtime.Spec {
	c := m.Config
	environment := c.HostEnvironment(id, record.HostID, record.HostToken)
	if m.PluginCatalogURL != "" {
		environment["KAMI_PLUGIN_CATALOG_URL"] = m.PluginCatalogURL
	}
	if m.AppCatalogURL != "" {
		environment["KAMI_APP_CATALOG_URL"] = m.AppCatalogURL
	}
	spec := runtime.Spec{
		DeploymentID: id, RunID: record.HostID,
		Environment:  environment,
		Storage:      runtime.Storage{Type: c.Storage.Type},
		StartTimeout: c.Runtime.StartTimeout,
		Image:        c.Runtime.Image,
		Docker: runtime.DockerOptions{
			EndpointHost: c.Runtime.Docker.EndpointHost,
			Platform:     c.Runtime.Docker.Platform,
		},
		ECI: runtime.ECIOptions{
			Region: c.Runtime.ECI.Region, VSwitchID: c.Runtime.ECI.VSwitchID,
			SecurityGroupID: c.Runtime.ECI.SecurityGroupID, ImageCacheID: c.Runtime.ECI.ImageCacheID,
			CPU: c.Runtime.ECI.CPU, MemoryGiB: c.Runtime.ECI.MemoryGiB,
		},
	}
	if m.containerized {
		spec.Docker.EndpointHost = "0.0.0.0"
	}
	if c.Storage.Type == "nas" {
		spec.Storage.MountTarget = c.Storage.NASMountTarget
		spec.Storage.Path = "/kami/" + id
	}
	return spec
}

func (m *Manager) hostFileStorage(id string, record Account) (kind, source string) {
	if m.Config.Runtime.Provider == "docker" {
		return "docker-volume", dock.DataVolumeName(id)
	}
	if m.Config.Storage.Type == "nas" {
		return "nas", m.spec(id, record).Storage.Path
	}
	return "instance", ""
}

func (m *Manager) Doctor(ctx context.Context) error {
	spec := m.spec("doctor", Account{HostID: uuid.NewString()})
	return m.Driver.Preflight(ctx, spec)
}

func (m *Manager) find(ctx context.Context, id string, record Account) (runtime.Instance, error) {
	if record.HostID == "" {
		return runtime.Instance{}, runtime.ErrNotFound
	}
	instance, err := m.Driver.Find(ctx, m.spec(id, record))
	if err == nil && (instance.RunID != record.HostID || instance.DeploymentID != id) {
		return runtime.Instance{}, errors.New("runtime resource identity does not match the Host")
	}
	return instance, err
}

// rediscover finds the endpoint of a Host that runs but lost its route, because
// a restarted container can return on another port. Open clients only retry their
// requests, so they would stay disconnected until the account is opened again.
// It never creates or starts a Host. The caller holds the account's lock.
func (m *Manager) rediscover(ctx context.Context, id string, record Account) Account {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	instance, err := m.find(ctx, id, record)
	if err != nil || instance.State != running || m.probe(ctx, instance.Endpoint, record.HostToken) != nil {
		return record
	}
	found := record
	found.HostEndpoint = instance.Endpoint
	if m.Store.Save(ctx, id, found) != nil {
		return record
	}
	return found
}

func (m *Manager) Ensure(ctx context.Context, id string) error {
	unlock, err := m.accountLocks.lock(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(ctx, m.Config.Runtime.StartTimeout)
	defer cancel()
	record, err := m.Store.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := m.Store.CheckHostStart(ctx, id); err != nil {
		return err
	}
	if record.DesiredState == running && record.HostEndpoint != "" {
		if m.probe(ctx, record.HostEndpoint, record.HostToken) == nil {
			return nil
		}
		record.HostEndpoint = ""
		if err := m.Store.Save(ctx, id, record); err != nil {
			return err
		}
	}
	instance, err := m.find(ctx, id, record)
	if err != nil && !errors.Is(err, runtime.ErrNotFound) {
		return err
	}
	if err == nil && instance.State == stopped && !m.Driver.Capabilities().RestartStopped {
		record.HostID, record.HostToken = "", ""
	}
	if record.HostID == "" {
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return err
		}
		record.HostID = uuid.NewString()
		record.HostToken = hex.EncodeToString(secret[:])
	}
	record.DesiredState = running
	if err := m.Store.Save(ctx, id, record); err != nil {
		return err
	}
	spec := m.spec(id, record)
	instance, err = m.Driver.Ensure(ctx, spec)
	if err != nil {
		return err
	}
	if instance.RunID != record.HostID || instance.DeploymentID != id {
		return errors.New("runtime resource identity does not match the Host")
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := m.probe(ctx, instance.Endpoint, record.HostToken); err == nil {
			record.HostEndpoint = instance.Endpoint
			if err := m.Store.Save(ctx, id, record); err != nil {
				return err
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("Host did not become ready: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func (m *Manager) control(ctx context.Context, endpoint, token, path string, expected int) error {
	if endpoint == "" {
		return errHostUnavailable
	}
	method := http.MethodPost
	if path == "/readyz" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := m.Client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != expected {
		return fmt.Errorf("Host control endpoint returned %d", res.StatusCode)
	}
	return nil
}

func (m *Manager) probe(ctx context.Context, endpoint, token string) error {
	return m.control(ctx, endpoint, token, "/readyz", http.StatusOK)
}
