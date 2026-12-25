package apps

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/net/http/httpguts"
	"kami/internal/credentials"
)

// What the owner decides about an App's requests: the keys it may use, each for one
// address, and the addresses that it may change with them without asking. The App
// database says where a key belongs. Its value is only in the credential store.

const maxKeyBytes = 16384

var keyName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// FetchPermission is one address that an App has a stored key for.
type FetchPermission struct {
	Address      string `json:"address"`
	AllowChanges bool   `json:"allowChanges"`
}

// UseKeys is called during Host setup, before the Store serves requests.
func (s *Store) UseKeys(keys *credentials.Store) { s.keys = keys }

// FromMarket reports whether an App came from the market. That is saved together
// with the App, so there is no moment when it counts as the owner's own.
func (s *Store) FromMarket(ctx context.Context, id string) (market bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM market_apps WHERE app_id=?)`, id).Scan(&market)
	return market, err
}

func keyPrefix(id string) string { return "app-" + id + "/" }

// exactOrigin refuses an address with a path, which would look narrower than it is.
func exactOrigin(raw string) (string, error) {
	u, err := fetchURL(raw)
	if err != nil {
		return "", err
	}
	if u.Path != "" && u.Path != "/" || u.RawQuery != "" {
		return "", ErrInvalid
	}
	return fetchOrigin(u), nil
}

// FetchKey reads a stored key for FetchOptions.Key.
func (s *Store) FetchKey(ctx context.Context, id, name string) (FetchKey, error) {
	var key FetchKey
	var credential string
	err := s.db.QueryRowContext(ctx, `SELECT address,header,credential FROM fetch_keys WHERE app_id=? AND name=?`, id, name).Scan(&key.Address, &key.Header, &credential)
	if errors.Is(err, sql.ErrNoRows) {
		return FetchKey{}, ErrNotFound
	}
	if err != nil {
		return FetchKey{}, err
	}
	record, err := s.keys.ReadRecord(credential)
	if err != nil {
		return FetchKey{}, err
	}
	if record == nil || record.Key == nil {
		return FetchKey{}, ErrNotFound
	}
	key.Value = *record.Key
	return key, nil
}

// SaveFetchKey stores a key or replaces the one with that name.
func (s *Store) SaveFetchKey(ctx context.Context, id, name string, key FetchKey) error {
	address, err := exactOrigin(key.Address)
	if err != nil {
		return err
	}
	if !keyName.MatchString(name) || !httpguts.ValidHeaderFieldName(key.Header) || strings.EqualFold(key.Header, "Host") ||
		key.Value == "" || len(key.Value) > maxKeyBytes || !httpguts.ValidHeaderFieldValue(key.Value) {
		return ErrInvalid
	}
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	// A new record each time, so a value is never read with another key's address.
	credential := keyPrefix(id) + "key-" + uuid.NewString()
	if _, err := s.keys.ModifyRecord(ctx, credential, func(*credentials.Record) (*credentials.Record, error) {
		return &credentials.Record{Kind: "api-key", Key: &key.Value}, nil
	}); err != nil {
		return err
	}
	var replaced string
	err = s.changeKeys(ctx, id, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT credential FROM fetch_keys WHERE app_id=? AND name=?`, id, name).Scan(&replaced)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO fetch_keys(app_id,name,address,header,credential) VALUES(?,?,?,?,?)
 ON CONFLICT(app_id,name) DO UPDATE SET address=excluded.address,header=excluded.header,credential=excluded.credential`, id, name, address, key.Header, credential)
		return err
	})
	unused := replaced
	if err != nil {
		unused = credential
	}
	if unused != "" {
		if err := s.keys.DeleteRecord(context.WithoutCancel(ctx), unused); err != nil {
			slog.Error("remove an unused App key", "app", id, "error", err) // Goes with the App.
		}
	}
	return err
}

// DeleteFetchKey removes the value first, so a failed deletion can be repeated.
func (s *Store) DeleteFetchKey(ctx context.Context, id, name string) error {
	var credential string
	err := s.db.QueryRowContext(ctx, `SELECT credential FROM fetch_keys WHERE app_id=? AND name=?`, id, name).Scan(&credential)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := s.keys.DeleteRecord(ctx, credential); err != nil {
		return err
	}
	return s.changeKeys(ctx, id, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM fetch_keys WHERE app_id=? AND name=? AND credential=?`, id, name, credential)
		return err
	})
}

// changeKeys also forgets the choice for an address whose last key went. A key
// that is added for it later starts with asking again.
func (s *Store) changeKeys(ctx context.Context, id string, change func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := change(tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fetch_permissions WHERE app_id=? AND address NOT IN (SELECT address FROM fetch_keys WHERE app_id=?)`, id, id); err != nil {
		return err
	}
	return tx.Commit()
}

// forgetKeys removes every key value of a deleted App.
func (s *Store) forgetKeys(ctx context.Context, id string) error {
	if s.keys == nil {
		return nil
	}
	return s.keys.UpdateRecords(ctx, func(records map[string]credentials.Record) error {
		for key := range records {
			if strings.HasPrefix(key, keyPrefix(id)) {
				delete(records, key)
			}
		}
		return nil
	})
}

// FetchPermissions lists the addresses that an App has a stored key for.
func (s *Store) FetchPermissions(ctx context.Context, id string) ([]FetchPermission, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT k.address, p.address IS NOT NULL FROM fetch_keys k
 LEFT JOIN fetch_permissions p ON p.app_id=k.app_id AND p.address=k.address WHERE k.app_id=? ORDER BY k.address`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	permissions := []FetchPermission{}
	for rows.Next() {
		var permission FetchPermission
		if err := rows.Scan(&permission.Address, &permission.AllowChanges); err != nil {
			return nil, err
		}
		permissions = append(permissions, permission)
	}
	return permissions, rows.Err()
}

// SetFetchPermission saves the owner's choice for one address.
func (s *Store) SetFetchPermission(ctx context.Context, id string, permission FetchPermission) error {
	address, err := exactOrigin(permission.Address)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var known bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM fetch_keys WHERE app_id=? AND address=?)`, id, address).Scan(&known); err != nil {
		return err
	}
	if !known {
		return ErrNotFound
	}
	change := `DELETE FROM fetch_permissions WHERE app_id=? AND address=?`
	if permission.AllowChanges {
		change = `INSERT OR IGNORE INTO fetch_permissions(app_id,address) VALUES(?,?)`
	}
	if _, err := tx.ExecContext(ctx, change, id, address); err != nil {
		return err
	}
	return tx.Commit()
}

// ChangesAllowed reads the saved choice for FetchOptions.ChangesAllowed.
func (s *Store) ChangesAllowed(ctx context.Context, id, address string) (allowed bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM fetch_permissions WHERE app_id=? AND address=?)`, id, address).Scan(&allowed)
	return allowed, err
}

// networkRoutes are for the owner's own clients, like the answers to approvals. The
// page bridge offers none of them, and no answer contains a key.
func (s *Store) networkRoutes(mux *http.ServeMux) {
	list := func(w http.ResponseWriter, r *http.Request) {
		permissions, err := s.FetchPermissions(r.Context(), r.PathValue("id"))
		respond(w, map[string]any{"addresses": permissions}, err)
	}
	mux.HandleFunc("GET /v1/apps/{id}/fetch-permissions", list)
	mux.HandleFunc("PUT /v1/apps/{id}/fetch-permissions", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Address      string `json:"address"`
			AllowChanges *bool  `json:"allowChanges"`
		}
		err := decode(w, r, &in)
		if err == nil && in.AllowChanges == nil {
			err = ErrInvalid
		}
		if err == nil {
			err = s.SetFetchPermission(r.Context(), r.PathValue("id"), FetchPermission{Address: in.Address, AllowChanges: *in.AllowChanges})
		}
		if err != nil {
			respond(w, nil, err)
			return
		}
		list(w, r)
	})
	mux.HandleFunc("PUT /v1/apps/{id}/fetch-keys/{name}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Address string `json:"address"`
			Header  string `json:"header"`
			Value   string `json:"value"`
		}
		err := decode(w, r, &in)
		if err == nil {
			err = s.SaveFetchKey(r.Context(), r.PathValue("id"), r.PathValue("name"), FetchKey{Address: in.Address, Header: in.Header, Value: in.Value})
		}
		if err != nil {
			respond(w, nil, err)
			return
		}
		list(w, r)
	})
	mux.HandleFunc("DELETE /v1/apps/{id}/fetch-keys/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.DeleteFetchKey(r.Context(), r.PathValue("id"), r.PathValue("name")); err != nil {
			respond(w, nil, err)
			return
		}
		list(w, r)
	})
}
