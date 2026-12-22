package spacemarket

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"go-bot/internal/accountsettings"
	"go-bot/internal/assets"
	"go-bot/internal/spaces"
)

type Operation struct {
	State    string `json:"state"`
	Received int64  `json:"received"`
	Total    int64  `json:"total"`
	Error    string `json:"error,omitempty"`
}
type View struct {
	Catalog       []Entry                                      `json:"catalog"`
	Installations map[string]accountsettings.SpaceInstallation `json:"installations"`
	Operations    map[string]Operation                         `json:"operations"`
	CatalogError  string                                       `json:"catalogError,omitempty"`
}
type Service struct {
	Remote      *Remote
	assets      *assets.Cache
	store       *spaces.Store
	account     *accountsettings.Store
	ctx         context.Context
	cancel      context.CancelFunc
	lifecycleMu sync.Mutex // Coordinates import and deletion without blocking download progress.
	mu          sync.Mutex
	operations  map[string]Operation
	wg          sync.WaitGroup
	closed      bool
}

func New(ctx context.Context, store *spaces.Store, account *accountsettings.Store, address string) *Service {
	if address == "" {
		address = DefaultURL
	}
	ctx, cancel := context.WithCancel(ctx)
	return &Service{Remote: NewRemote(address), assets: assets.New("spaces"), store: store, account: account, ctx: ctx, cancel: cancel, operations: map[string]Operation{}}
}
func (s *Service) Close() { s.mu.Lock(); s.closed = true; s.cancel(); s.mu.Unlock(); s.wg.Wait() }
func (s *Service) Run() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	s.Remote.Run(s.ctx, func(err error) { slog.Warn("refresh Space catalog", "error", err) })
}
func (s *Service) View() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.Remote.Entries()
	v := View{Catalog: entries, Installations: s.account.Snapshot().Spaces, Operations: map[string]Operation{}}
	if err != nil {
		v.Catalog = []Entry{}
		v.CatalogError = "space_catalog_unavailable"
	}
	if v.Installations == nil {
		v.Installations = map[string]accountsettings.SpaceInstallation{}
	}
	for id, origin := range v.Installations {
		if _, err := s.store.Get(s.ctx, origin.SpaceID); errors.Is(err, spaces.ErrNotFound) {
			delete(v.Installations, id)
		}
	}
	for id, op := range s.operations {
		v.Operations[id] = op
	}
	return v
}

// Install creates the Space once. A repeated request changes nothing.
func (s *Service) Install(id, language string) error { return s.start(id, language, false) }

// Update replaces the application of an installed Space with the catalog's
// package. The Space keeps its ID, title, JSON and uploads.
func (s *Service) Update(id, language string) error { return s.start(id, language, true) }

func (s *Service) start(id, language string, update bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("Space market is stopping")
	}
	origin, installed := s.account.Snapshot().Spaces[id]
	if installed {
		if _, err := s.store.Get(s.ctx, origin.SpaceID); errors.Is(err, spaces.ErrNotFound) {
			installed = false
		} else if err != nil {
			return err
		}
	}
	if update && !installed {
		return spaces.ErrNotFound
	}
	if installed && !update {
		return nil
	}
	if op, ok := s.operations[id]; ok && op.State != "failed" {
		return nil
	}
	entries, err := s.Remote.Entries()
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.ID != id {
			continue
		}
		if update && e.PackageID == origin.PackageID {
			return nil
		}
		s.operations[id] = Operation{State: "downloading", Total: e.Size}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			ctx, cancel := context.WithTimeout(s.ctx, 15*time.Minute)
			defer cancel()
			err := s.install(ctx, e, language, update)
			s.mu.Lock()
			defer s.mu.Unlock()
			if err != nil {
				slog.Warn("install public Space", "id", e.ID, "update", update, "error", err)
				message := "Space installation failed. Please retry."
				if update {
					message = "Space update failed. Please retry."
				}
				s.operations[id] = Operation{State: "failed", Error: message}
			} else {
				delete(s.operations, id)
			}
		}()
		return nil
	}
	return spaces.ErrNotFound
}

type progressWriter struct {
	service *Service
	id      string
	file    *os.File
}

func (w progressWriter) Write(b []byte) (int, error) {
	n, err := w.file.Write(b)
	w.service.mu.Lock()
	op := w.service.operations[w.id]
	op.Received += int64(n)
	w.service.operations[w.id] = op
	w.service.mu.Unlock()
	return n, err
}
func (s *Service) install(ctx context.Context, e Entry, language string, update bool) error {
	dir, err := os.MkdirTemp("", "go-bot-space-install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.PackageURL, nil)
	if err != nil {
		return err
	}
	client := *s.Remote.Client
	client.Timeout = 15 * time.Minute
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("Space package download failed")
	}
	if res.ContentLength > maxPackageBytes {
		return errors.New("Space package exceeds 1 GiB")
	}
	f, err := os.Create(filepath.Join(dir, "package.zip"))
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(progressWriter{s, e.ID, f}, io.LimitReader(res.Body, e.Size+1))
	err = errors.Join(copyErr, f.Close())
	if err != nil {
		return err
	}
	if n > maxPackageBytes || n != e.Size {
		return errors.New("Space package size does not match catalog")
	}
	s.mu.Lock()
	op := s.operations[e.ID]
	op.State = "installing"
	s.operations[e.ID] = op
	s.mu.Unlock()
	unpacked := filepath.Join(dir, "unpacked")
	if err := extract(ctx, filepath.Join(dir, "package.zip"), unpacked); err != nil {
		return err
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	project, app := filepath.Join(unpacked, "project"), filepath.Join(unpacked, "app")
	record := func(v spaces.Space) error {
		return s.account.Update(ctx, func(d *accountsettings.Data) error {
			if d.Spaces == nil {
				d.Spaces = map[string]accountsettings.SpaceInstallation{}
			}
			d.Spaces[e.ID] = accountsettings.SpaceInstallation{SpaceID: v.ID, CatalogURL: s.Remote.URL, PackageID: e.PackageID, PackageURL: e.PackageURL, InstalledAt: time.Now().UTC().Format(time.RFC3339Nano)}
			return nil
		})
	}
	if update {
		// The Space may have been deleted during the download.
		origin, installed := s.account.Snapshot().Spaces[e.ID]
		if !installed {
			return spaces.ErrNotFound
		}
		v, err := s.store.Replace(ctx, origin.SpaceID, project, app)
		if err != nil {
			return err
		}
		return record(v)
	}
	_, err = s.store.Import(ctx, e.Name.In(language), "other", project, app, record)
	return err
}

func jsonReply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Path, func(w http.ResponseWriter, r *http.Request) { jsonReply(w, 200, s.View()) })
	begin := func(w http.ResponseWriter, r *http.Request, start func(id, language string) error) {
		var in struct {
			Language string `json:"language"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if err := d.Decode(&in); err != nil || d.Decode(new(any)) != io.EOF {
			jsonReply(w, 400, map[string]string{"error": "invalid_space_install"})
			return
		}
		if err := start(r.PathValue("id"), in.Language); err != nil {
			status := 503
			if errors.Is(err, spaces.ErrNotFound) {
				status = 404
			}
			jsonReply(w, status, map[string]string{"error": err.Error()})
			return
		}
		jsonReply(w, 202, s.View())
	}
	mux.HandleFunc("POST "+Path+"/{id}/install", func(w http.ResponseWriter, r *http.Request) { begin(w, r, s.Install) })
	mux.HandleFunc("POST "+Path+"/{id}/update", func(w http.ResponseWriter, r *http.Request) { begin(w, r, s.Update) })
	mux.HandleFunc("GET "+Path+"/{id}/assets/{name}", s.serveAsset)
	return mux
}

// Delete removes either a market installation or an ordinary locally-created
// Space. A repeated request also completes cleanup after an interrupted delete.
func (s *Service) Delete(ctx context.Context, id string) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if err := s.store.Delete(ctx, id); err != nil {
		return err
	}
	return s.account.Update(ctx, func(d *accountsettings.Data) error {
		for key, origin := range d.Spaces {
			if origin.SpaceID == id {
				delete(d.Spaces, key)
			}
		}
		return nil
	})
}

// SpaceHandler coordinates local deletion with account installation records.
func (s *Service) SpaceHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /v1/spaces/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Delete(r.Context(), r.PathValue("id")); err != nil {
			status := 503
			if errors.Is(err, spaces.ErrNotFound) {
				status = 404
			}
			jsonReply(w, status, map[string]string{"error": "space_delete_failed"})
			return
		}
		jsonReply(w, 200, map[string]bool{"deleted": true})
	})
	mux.Handle("/", s.store.Handler())

	return mux
}
