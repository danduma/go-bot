// Package spacemarket owns public Space discovery and installation on the Host.
package spacemarket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"kami/internal/spacemarket/protocol"
)

const DefaultURL = protocol.DefaultURL
const Path = protocol.Path

var identifier = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

type Text map[string]string

func (t Text) In(language string) string {
	if v := t[language]; v != "" {
		return v
	}
	if strings.HasPrefix(language, "zh") && t["zh-CN"] != "" {
		return t["zh-CN"]
	}
	return t["en"]
}

type Entry struct {
	ID          string   `json:"id"`
	Name        Text     `json:"name"`
	Summary     Text     `json:"summary"`
	Description Text     `json:"description"`
	Icon        string   `json:"icon,omitempty"`
	Maintainer  string   `json:"maintainer"`
	License     string   `json:"license"`
	SourceURL   string   `json:"sourceUrl"`
	PackageID   string   `json:"packageId"`
	PackageURL  string   `json:"packageUrl"`
	Size        int64    `json:"size"`
	AssetsURL   string   `json:"assetsUrl,omitempty"`
	AssetBase   string   `json:"assetBase,omitempty"` // Historical release directories.
	Screenshots []string `json:"screenshots"`
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && u.User == nil && u.Fragment == "" &&
		(u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1" || u.Hostname() == "host.docker.internal"))
}

func parse(data []byte) ([]Entry, error) {
	var entries []Entry
	if err := json.Unmarshal(data, &entries); err != nil || entries == nil {
		return nil, errors.New("invalid Space catalog")
	}
	seen := map[string]bool{}
	for _, e := range entries {
		assetsValid := e.AssetsURL != "" && validURL(e.AssetsURL) || e.AssetsURL == "" && validURL(e.AssetBase) && strings.HasSuffix(e.AssetBase, "/")
		if !identifier.MatchString(e.ID) || len(e.ID) > 80 || seen[e.ID] || strings.TrimSpace(e.Name["en"]) == "" || len(e.Name["en"]) > 200 || e.Summary["en"] == "" || e.PackageID == "" || e.Size <= 0 || e.Size > maxPackageBytes || !validURL(e.PackageURL) || !validURL(e.SourceURL) || !assetsValid {
			return nil, fmt.Errorf("invalid Space catalog entry %q", e.ID)
		}
		for _, name := range e.Name {
			if len(name) > 200 {
				return nil, errors.New("Space title exceeds 200 bytes")
			}
		}
		for _, name := range e.Screenshots {
			if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\?#\x00") {
				return nil, errors.New("invalid Space screenshot")
			}
		}
		seen[e.ID] = true
	}
	return entries, nil
}

// Remote keeps the last valid directory in Host memory. Client reads never
// fetch upstream and a failed refresh never discards the previous snapshot.
type Remote struct {
	URL       string
	Client    *http.Client
	Interval  time.Duration
	refreshMu sync.Mutex
	mu        sync.RWMutex
	entries   []Entry
	etag      string
}

func NewRemote(address string) *Remote {
	return &Remote{URL: address, Client: &http.Client{Timeout: 15 * time.Second}, Interval: 5 * time.Minute}
}
func (m *Remote) Entries() ([]Entry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.entries == nil {
		return nil, errors.New("space_catalog_unavailable")
	}
	b, _ := json.Marshal(m.entries)
	var out []Entry
	_ = json.Unmarshal(b, &out)
	return out, nil
}
func (m *Remote) Refresh(ctx context.Context) error {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
	if err != nil {
		return err
	}
	m.mu.RLock()
	etag, present := m.etag, m.entries != nil
	m.mu.RUnlock()
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-cache")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	res, err := m.Client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == 304 && present {
		return nil
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("Space catalog returned HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, (4<<20)+1))
	if err != nil {
		return err
	}
	if len(b) > 4<<20 {
		return errors.New("Space catalog exceeds 4 MiB")
	}
	entries, err := parse(b)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.entries, m.etag = entries, res.Header.Get("ETag")
	m.mu.Unlock()
	return nil
}
func (m *Remote) Run(ctx context.Context, onError func(error)) {
	refresh := func() {
		if err := m.Refresh(ctx); err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
	}
	refresh()
	interval := m.Interval
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh()
		}
	}
}
