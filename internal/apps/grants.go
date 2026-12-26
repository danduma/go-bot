package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
)

// Grants are what the owner lets an App from the market do beyond its page and its
// records. Such an App begins with none. The owner's own Apps need none.
type Grants struct {
	AllowAsk              bool     `json:"allowAsk"`
	AllowJobs             bool     `json:"allowJobs"`
	NetworkOrigins        []string `json:"networkOrigins"` // Exact origins, also in the home network.
	Connections           []string `json:"connections"`    // IDs of connected accounts. One can be gone by now.
	AllowConnectionWrites bool     `json:"allowConnectionWrites"`
}

// GrantsView adds what the owner needs to know to decide.
type GrantsView struct {
	Market          bool     `json:"market"`
	DeclaredNetwork []string `json:"declaredNetwork"` // From kami.json; allowed without a grant.
	HasJobs         bool     `json:"hasJobs"`
	Grants
}

// Grants returns what the owner allowed an App, which is nothing until it is saved.
func (s *Store) Grants(ctx context.Context, id string) (Grants, error) {
	grants := Grants{NetworkOrigins: []string{}, Connections: []string{}}
	var origins, connections string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(g.allow_ask,0),COALESCE(g.allow_jobs,0),COALESCE(g.network_origins,'[]'),COALESCE(g.connections,'[]'),COALESCE(g.allow_connection_writes,0)
 FROM apps a LEFT JOIN app_grants g ON g.app_id=a.id WHERE a.id=?`, id).
		Scan(&grants.AllowAsk, &grants.AllowJobs, &origins, &connections, &grants.AllowConnectionWrites)
	if errors.Is(err, sql.ErrNoRows) {
		return Grants{}, ErrNotFound
	}
	if err != nil {
		return Grants{}, err
	}
	if err := errors.Join(json.Unmarshal([]byte(origins), &grants.NetworkOrigins), json.Unmarshal([]byte(connections), &grants.Connections)); err != nil {
		return Grants{}, err
	}
	return grants, nil
}

func (s *Store) GrantsView(ctx context.Context, id string) (GrantsView, error) {
	app, err := s.Get(ctx, id)
	if err != nil {
		return GrantsView{}, err
	}
	grants, err := s.Grants(ctx, id)
	if err != nil {
		return GrantsView{}, err
	}
	// What kami.json says is only a hint here. A broken one must not keep the owner
	// from taking something back.
	declared, err := s.NetworkAddresses(ctx, id)
	if err != nil {
		slog.Warn("read the addresses of an App for its permissions", "app", id, "error", err)
	}
	if declared == nil {
		declared = []string{}
	}
	return GrantsView{Market: app.Market, DeclaredNetwork: declared, HasJobs: s.hasJobs(id), Grants: grants}, nil
}

// hasJobs reports whether the live build's kami.json lists jobs.
func (s *Store) hasJobs(id string) bool {
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	raw, err := s.manifest(id)
	if err != nil || raw == nil {
		return false
	}
	var content struct {
		Jobs []json.RawMessage `json:"jobs"`
	}
	return json.Unmarshal(raw, &content) == nil && len(content.Jobs) > 0
}

// SaveGrants replaces everything that the owner allowed an App.
func (s *Store) SaveGrants(ctx context.Context, id string, grants Grants) (GrantsView, error) {
	origins, connections := []string{}, []string{}
	for _, raw := range grants.NetworkOrigins {
		origin, err := exactOrigin(strings.TrimSpace(raw))
		if err != nil {
			return GrantsView{}, err
		}
		if !slices.Contains(origins, origin) {
			origins = append(origins, origin)
		}
	}
	for _, connection := range grants.Connections {
		if connection = strings.TrimSpace(connection); connection != "" && !slices.Contains(connections, connection) {
			connections = append(connections, connection)
		}
	}
	savedOrigins, err := json.Marshal(origins)
	if err != nil {
		return GrantsView{}, err
	}
	savedConnections, err := json.Marshal(connections)
	if err != nil {
		return GrantsView{}, err
	}
	// A client that leaves now could otherwise get its choice saved without a word to
	// OnGrantsChanged, and a job that was just forbidden would go on.
	result, err := s.db.ExecContext(context.WithoutCancel(ctx), `INSERT INTO app_grants(app_id,allow_ask,allow_jobs,network_origins,connections,allow_connection_writes)
 SELECT id,?,?,?,?,? FROM apps WHERE id=?
 ON CONFLICT(app_id) DO UPDATE SET allow_ask=excluded.allow_ask,allow_jobs=excluded.allow_jobs,network_origins=excluded.network_origins,
 connections=excluded.connections,allow_connection_writes=excluded.allow_connection_writes`,
		grants.AllowAsk, grants.AllowJobs, string(savedOrigins), string(savedConnections), grants.AllowConnectionWrites, id)
	if err != nil {
		return GrantsView{}, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return GrantsView{}, err
	} else if n == 0 {
		return GrantsView{}, ErrNotFound
	}
	if s.OnGrantsChanged != nil {
		s.OnGrantsChanged()
	}
	return s.GrantsView(ctx, id)
}

// grantRoutes are for the owner's own clients. Neither the page bridge nor the socket
// of the jobs offers them, so an App cannot allow itself anything.
func (s *Store) grantRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/apps/{id}/grants", func(w http.ResponseWriter, r *http.Request) {
		view, err := s.GrantsView(r.Context(), r.PathValue("id"))
		respond(w, view, err)
	})
	mux.HandleFunc("PUT /v1/apps/{id}/grants", func(w http.ResponseWriter, r *http.Request) {
		var in Grants
		if err := decode(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		view, err := s.SaveGrants(r.Context(), r.PathValue("id"), in)
		respond(w, view, err)
	})
}

// RemoveConnectionGrants forgets a deleted account in every App's permissions.
// The connector service retires the ID, so a stale client saving it again cannot
// grant access to a replacement account. Unknown IDs remain harmless input.
func (s *Store) RemoveConnectionGrants(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(context.WithoutCancel(ctx), `UPDATE app_grants
 SET connections=(SELECT json_group_array(value) FROM json_each(app_grants.connections) WHERE value<>?)
 WHERE EXISTS(SELECT 1 FROM json_each(app_grants.connections) WHERE value=?)`, id, id)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed > 0 && s.OnGrantsChanged != nil {
		s.OnGrantsChanged()
	}
	return nil
}
