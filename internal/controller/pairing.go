package controller

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	pairingsPath      = "/v1/pairings"
	redeemPairingPath = pairingsPath + "/redeem"
	pairingPrefix     = "pairing:"
	pairingLifetime   = 5 * time.Minute
)

var errPairingNotFound = errors.New("pairing_code_invalid")

// Pairing lets one more client sign in to an account. Like sessions, stores
// keep it under the hash of its code.
type Pairing struct {
	User string `json:"user"`
	// Credential and Session name the password and the client that made the
	// code. A new password or signing that client out ends the code too.
	Credential string `json:"credential"`
	Session    string `json:"session"`
}

func (s *RedisStore) SavePairing(ctx context.Context, key string, pairing Pairing, lifetime time.Duration) error {
	data, err := json.Marshal(pairing)
	if err != nil {
		return err
	}
	return s.client.Set(ctx, pairingPrefix+key, data, lifetime).Err()
}

// TakePairing reads and removes a pairing in one step, so only one client gets it.
func (s *RedisStore) TakePairing(ctx context.Context, key string) (Pairing, error) {
	data, err := s.client.GetDel(ctx, pairingPrefix+key).Bytes()
	if errors.Is(err, redis.Nil) {
		return Pairing{}, errPairingNotFound
	}
	if err != nil {
		return Pairing{}, err
	}
	var pairing Pairing
	return pairing, json.Unmarshal(data, &pairing)
}

func (m *Manager) redeemPairing(ctx context.Context, code string) (SignIn, error) {
	pairing, err := m.Store.TakePairing(ctx, hashToken(code))
	if err != nil {
		return SignIn{}, err
	}
	account, err := m.Store.Get(ctx, pairing.User)
	if errors.Is(err, ErrAccountNotFound) || err == nil && hashToken(account.PasswordHash) != pairing.Credential {
		return SignIn{}, errPairingNotFound
	}
	if err != nil {
		return SignIn{}, err
	}
	if _, err := m.Store.Session(ctx, pairing.Session); errors.Is(err, ErrSessionNotFound) {
		return SignIn{}, errPairingNotFound
	} else if err != nil {
		return SignIn{}, err
	}
	// The session keeps the code's credential, so a password set meanwhile ends it.
	return openSession(ctx, m.Store, pairing.User, pairing.Credential)
}

func (m *Manager) pairingsHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	if r.URL.Path == redeemPairingPath {
		var input struct {
			Code string `json:"code"`
		}
		if err := decodeJSON(http.MaxBytesReader(w, r.Body, 1024), &input); err != nil || input.Code == "" {
			httpError(w, http.StatusBadRequest, "invalid pairing request")
			return
		}
		signIn, err := m.redeemPairing(r.Context(), input.Code)
		switch {
		case err == nil:
			writeSignIn(w, r, http.StatusOK, signIn)
		case errors.Is(err, errPairingNotFound):
			httpError(w, http.StatusGone, err.Error())
		default:
			httpError(w, http.StatusServiceUnavailable, "account store unavailable")
		}
		return
	}
	if _, ok := m.requireUser(w, r); !ok {
		return
	}
	if err := decodeJSON(http.MaxBytesReader(w, r.Body, 1024), &struct{}{}); err != nil {
		httpError(w, http.StatusBadRequest, "invalid pairing request")
		return
	}
	// The issuing session names the account and password, even if either changes now.
	issuer := hashToken(requestToken(r))
	session, err := m.Store.Session(r.Context(), issuer)
	if errors.Is(err, ErrSessionNotFound) {
		httpError(w, http.StatusUnauthorized, "sign_in_required")
		return
	}
	code := rand.Text()
	expires := time.Now().Add(pairingLifetime)
	if err == nil {
		err = m.Store.SavePairing(r.Context(), hashToken(code), Pairing{User: session.User, Credential: session.Credential, Session: issuer}, pairingLifetime)
	}
	if err != nil {
		httpError(w, http.StatusServiceUnavailable, "account store unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"code": code, "expiresAt": expires.UTC().Format(time.RFC3339)})
}
