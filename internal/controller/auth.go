package controller

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	sessionCookie = "kami_session"
	// SessionTokenHeader asks for the token in the reply. Native clients keep it
	// in the system's secure storage. Browsers only ever get the HttpOnly cookie.
	SessionTokenHeader = "X-Kami-Session"
	// Browsers keep a cookie for at most 400 days. Each visit renews it, so a
	// device in use stays signed in.
	cookieLifetime     = 400 * 24 * time.Hour
	maxFailedSignIns   = 10
	failedSignInWindow = 15 * time.Minute
)

var (
	ErrSessionNotFound  = errors.New("session not found")
	errInvalidPassword  = errors.New("use a password of 8 to 256 characters")
	errWrongCredentials = errors.New("wrong_credentials")
	errPasswordNotSet   = errors.New("password_not_set")
	errTooManySignIns   = errors.New("too_many_sign_ins")
)

// Session is one signed-in client. Stores keep it under the hash of its token,
// so their contents cannot be used to sign in.
type Session struct {
	User string `json:"user"`
	// Credential names the password this session was opened with. Setting a new
	// password therefore ends every earlier session.
	Credential string `json:"credential"`
	// AppAccess is the hash of the key that opens this session's app files.
	AppAccess string `json:"appAccess"`
}

// SignIn is what a client receives once.
type SignIn struct {
	UserID string `json:"userId"`
	// AppAccess opens published app files and nothing else. Apps run in
	// sandboxed frames that can send neither the cookie nor a header, so their
	// URLs carry this key instead.
	AppAccess string `json:"appAccess"`
	Token     string `json:"token,omitempty"`
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func appAccess(token string) string { return hashToken("kami app files\x00" + token) }

// Argon2id with the parameters OWASP recommends. Each hash takes 19 MiB, so only
// a few run at once.
const argonMemory, argonTime, argonThreads = 19 * 1024, 2, 1

var hashing = make(chan struct{}, 4)

func derive(password string, salt []byte) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, 32)
}

func hashPassword(password string) (string, error) {
	if n := utf8.RuneCountInString(password); !utf8.ValidString(password) || n < 8 || n > 256 {
		return "", errInvalidPassword
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	encode := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads, encode(salt), encode(derive(password, salt))), nil
}

// passwordMatches does the same work for an account without a password, so the
// time taken does not reveal which accounts exist.
func passwordMatches(hash, password string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 {
		derive(password, make([]byte, 16))
		return false
	}
	salt, saltErr := base64.RawStdEncoding.DecodeString(parts[4])
	want, wantErr := base64.RawStdEncoding.DecodeString(parts[5])
	return saltErr == nil && wantErr == nil && subtle.ConstantTimeCompare(derive(password, salt), want) == 1
}

// OpenSession signs an account in without its password. Callers must have
// checked it, or be the operator of this server.
func OpenSession(ctx context.Context, store AccountStore, user string) (SignIn, error) {
	account, err := store.Get(ctx, user)
	if err != nil {
		return SignIn{}, err
	}
	return openSession(ctx, store, user, hashToken(account.PasswordHash))
}

func openSession(ctx context.Context, store AccountStore, user, credential string) (SignIn, error) {
	token := rand.Text()
	access := appAccess(token)
	session := Session{User: user, Credential: credential, AppAccess: hashToken(access)}
	if err := store.SaveSession(ctx, hashToken(token), session); err != nil {
		return SignIn{}, err
	}
	return SignIn{UserID: user, AppAccess: access, Token: token}, nil
}

// CloseSession signs a client out.
func CloseSession(ctx context.Context, store AccountStore, token string) error {
	return store.DeleteSession(ctx, hashToken(token))
}

// SetPassword replaces an account's password and signs out all its clients.
func SetPassword(ctx context.Context, store AccountStore, user, password string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return store.SetPassword(ctx, user, hash)
}

func (m *Manager) signIn(ctx context.Context, user, password string) (SignIn, error) {
	if !userName.MatchString(user) || len(password) > 1024 {
		return SignIn{}, errWrongCredentials
	}
	// Count the attempt first, so parallel guesses cannot pass the limit together.
	attempts, err := m.Store.CountSignIn(ctx, user)
	if err != nil {
		return SignIn{}, err
	}
	if attempts > maxFailedSignIns {
		return SignIn{}, errTooManySignIns
	}
	account, err := m.Store.Get(ctx, user)
	if err != nil && !errors.Is(err, ErrAccountNotFound) {
		return SignIn{}, err
	}
	if err == nil && account.PasswordHash == "" {
		return SignIn{}, errPasswordNotSet
	}
	if !passwordMatches(account.PasswordHash, password) {
		return SignIn{}, errWrongCredentials
	}
	if err := m.Store.ClearSignIns(ctx, user); err != nil {
		return SignIn{}, err
	}
	return OpenSession(ctx, m.Store, user)
}

func requestToken(r *http.Request) string {
	if token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found {
		return token
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		return cookie.Value
	}
	return ""
}

// signedInUser returns the account whose session or app key came with a request.
func (m *Manager) signedInUser(r *http.Request) (string, error) {
	var session Session
	var err error
	if key := appFileAccess(r); key != "" {
		session, err = m.Store.AppSession(r.Context(), hashToken(key))
		if err == nil && session.AppAccess != hashToken(key) {
			err = ErrSessionNotFound
		}
	} else if token := requestToken(r); token != "" {
		session, err = m.Store.Session(r.Context(), hashToken(token))
	} else {
		err = ErrSessionNotFound
	}
	if err != nil {
		return "", err
	}
	account, err := m.Store.Get(r.Context(), session.User)
	if errors.Is(err, ErrAccountNotFound) || err == nil && session.Credential != hashToken(account.PasswordHash) {
		return "", ErrSessionNotFound
	}
	if err != nil {
		return "", err
	}
	// Clients name the account they show. Another tab may have signed in to a
	// different one since, and must not fill this page with its data.
	if shown := r.Header.Get(UserHeader); shown != "" && shown != session.User {
		return "", ErrSessionNotFound
	}
	return session.User, nil
}

// requireUser answers requests that are not signed in.
func (m *Manager) requireUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, err := m.signedInUser(r)
	switch {
	case err == nil:
		return id, true
	case errors.Is(err, ErrSessionNotFound):
		httpError(w, http.StatusUnauthorized, "sign_in_required")
	default:
		httpError(w, http.StatusServiceUnavailable, "account store unavailable")
	}
	return "", false
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, age int) {
	forwarded, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", MaxAge: age, HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || strings.TrimSpace(forwarded) == "https",
	})
}

// renewSessionCookie restarts the browser's limit on how long it keeps a cookie.
func renewSessionCookie(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil && r.Header.Get("Authorization") == "" {
		setSessionCookie(w, r, cookie.Value, int(cookieLifetime.Seconds()))
	}
}

func writeSignIn(w http.ResponseWriter, r *http.Request, status int, signIn SignIn) {
	if r.Header.Get(SessionTokenHeader) != "token" {
		setSessionCookie(w, r, signIn.Token, int(cookieLifetime.Seconds()))
		signIn.Token = ""
	}
	writeJSON(w, status, signIn)
}

func (m *Manager) sessionHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var input struct {
			UserID   string `json:"userId"`
			Password string `json:"password"`
		}
		if err := decodeJSON(http.MaxBytesReader(w, r.Body, 16<<10), &input); err != nil {
			httpError(w, http.StatusBadRequest, "invalid sign-in request")
			return
		}
		signIn, err := m.signIn(r.Context(), input.UserID, input.Password)
		switch {
		case err == nil:
			writeSignIn(w, r, http.StatusOK, signIn)
		case errors.Is(err, errTooManySignIns):
			w.Header().Set("Retry-After", strconv.Itoa(int(failedSignInWindow.Seconds())))
			httpError(w, http.StatusTooManyRequests, err.Error())
		case errors.Is(err, errPasswordNotSet):
			httpError(w, http.StatusForbidden, err.Error())
		case errors.Is(err, errWrongCredentials):
			httpError(w, http.StatusUnauthorized, err.Error())
		default:
			httpError(w, http.StatusServiceUnavailable, "account store unavailable")
		}
	case http.MethodDelete:
		if token := requestToken(r); token != "" {
			if err := CloseSession(r.Context(), m.Store, token); err != nil {
				httpError(w, http.StatusServiceUnavailable, "account store unavailable")
				return
			}
		}
		setSessionCookie(w, r, "", -1)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "POST, DELETE")
		httpError(w, http.StatusMethodNotAllowed, "method_not_allowed")
	}
}
