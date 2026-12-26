package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func (s *memoryStore) SetPassword(_ context.Context, id, hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.records[id]
	if !ok {
		return ErrAccountNotFound
	}
	record.PasswordHash = hash
	s.records[id] = record
	delete(s.signIns, id)
	return nil
}

func (s *memoryStore) SaveSession(_ context.Context, key string, session Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions == nil {
		s.sessions = map[string]Session{}
	}
	s.sessions[key] = session
	return nil
}

func (s *memoryStore) Session(_ context.Context, key string) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[key]
	if !ok {
		return Session{}, ErrSessionNotFound
	}
	return session, nil
}

func (s *memoryStore) AppSession(_ context.Context, access string) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, session := range s.sessions {
		if session.AppAccess == access {
			return session, nil
		}
	}
	return Session{}, ErrSessionNotFound
}

func (s *memoryStore) DeleteSession(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, key)
	return nil
}

func (s *memoryStore) CountSignIn(_ context.Context, id string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.signIns == nil {
		s.signIns = map[string]int64{}
	}
	s.signIns[id]++
	return s.signIns[id], nil
}

func (s *memoryStore) ClearSignIns(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.signIns, id)
	return nil
}

// signedIn serves each request with a session of the account it names, as the
// clients do. Accounts that do not exist stay signed out.
func signedIn(m *Manager) http.Handler {
	handler := m.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user := r.Header.Get(UserHeader); user != "" {
			if signIn, err := OpenSession(r.Context(), m.Store, user); err == nil {
				r.Header.Set("Authorization", "Bearer "+signIn.Token)
			}
		}
		handler.ServeHTTP(w, r)
	})
}

type authCall struct {
	method, path, body string
	header             map[string]string
}

func (c authCall) do(t *testing.T, handler http.Handler) (*httptest.ResponseRecorder, SignIn) {
	t.Helper()
	r := httptest.NewRequest(c.method, "http://127.0.0.1:8080"+c.path, strings.NewReader(c.body))
	for key, value := range c.header {
		r.Header.Set(key, value)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var signIn SignIn
	_ = json.Unmarshal(w.Body.Bytes(), &signIn)
	return w, signIn
}

const aliceAccount = `{"userId":"alice","password":"correct horse"}`

func native(token string) map[string]string {
	header := map[string]string{SessionTokenHeader: "token"}
	if token != "" {
		header["Authorization"] = "Bearer " + token
	}
	return header
}

func testAuthentication(t *testing.T, store AccountStore) {
	m := &Manager{Store: store}
	handler := m.Handler()
	expect := func(name string, c authCall, code int, message string) SignIn {
		t.Helper()
		w, signIn := c.do(t, handler)
		if w.Code != code || !strings.Contains(w.Body.String(), message) {
			t.Fatalf("%s: %d %s, want %d %s", name, w.Code, w.Body, code, message)
		}
		return signIn
	}
	expect("short password", authCall{method: "POST", path: "/v1/accounts", body: `{"userId":"alice","password":"short"}`}, 400, "8 to 256")
	expect("no password", authCall{method: "POST", path: "/v1/accounts", body: `{"userId":"alice"}`}, 400, "8 to 256")

	// Accounts are created on the server's web page. Clients that ask for a token only sign in.
	expect("native registration", authCall{method: "POST", path: "/v1/accounts", body: aliceAccount, header: native("")}, 403, "create_account_on_web")
	expect("native registration saved nothing", authCall{method: "POST", path: "/v1/session", body: aliceAccount, header: native("")}, 401, "wrong_credentials")

	// A browser gets the session only as a cookie that scripts cannot read.
	w, signIn := authCall{method: "POST", path: "/v1/accounts", body: aliceAccount, header: map[string]string{"X-Forwarded-Proto": "https"}}.do(t, handler)
	cookies := w.Result().Cookies()
	if w.Code != 201 || signIn.UserID != "alice" || signIn.AppAccess == "" || signIn.Token != "" || len(cookies) != 1 {
		t.Fatal(w.Code, w.Body, cookies)
	}
	if c := cookies[0]; !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || strings.Contains(w.Body.String(), c.Value) {
		t.Fatal("unsafe cookie", c)
	}
	expect("cookie", authCall{method: "GET", path: "/v1/clients", header: map[string]string{"Cookie": cookies[0].Name + "=" + cookies[0].Value}}, 200, "")
	expect("duplicate account", authCall{method: "POST", path: "/v1/accounts", body: aliceAccount}, 409, "exists")

	// The name alone opens nothing.
	expect("name only", authCall{method: "GET", path: "/v1/clients", header: map[string]string{UserHeader: "alice"}}, 401, "sign_in_required")
	expect("name in the URL", authCall{method: "GET", path: "/assets/plugins/x/icon.png?userId=alice"}, 401, "sign_in_required")
	expect("made-up token", authCall{method: "GET", path: "/v1/clients", header: native("alice")}, 401, "sign_in_required")
	expect("wrong password", authCall{method: "POST", path: "/v1/session", body: `{"userId":"alice","password":"wrong horse"}`}, 401, "wrong_credentials")
	expect("unknown account", authCall{method: "POST", path: "/v1/session", body: `{"userId":"nobody","password":"wrong horse"}`}, 401, "wrong_credentials")

	phone := expect("native sign-in", authCall{method: "POST", path: "/v1/session", body: aliceAccount, header: native("")}, 200, "")
	if phone.Token == "" {
		t.Fatal("native client received no token")
	}
	laptop := expect("second client", authCall{method: "POST", path: "/v1/session", body: aliceAccount, header: native("")}, 200, "")
	expect("bearer", authCall{method: "GET", path: "/v1/clients", header: native(phone.Token)}, 200, "")
	other := native(phone.Token)
	other[UserHeader] = "bob"
	expect("page of another account", authCall{method: "GET", path: "/v1/clients", header: other}, 401, "sign_in_required")

	// The app key opens app files only.
	app := "/v1/apps/" + uuid.NewString()
	files := []string{app + "/app/" + phone.AppAccess + "/main.js", app + "/assets/" + uuid.NewString() + "/content?inline=1&access=" + phone.AppAccess}
	for _, path := range files {
		expect("app file", authCall{method: "GET", path: path}, 503, "Host is unavailable")
	}
	expect("app file by name", authCall{method: "GET", path: app + "/app/alice/main.js"}, 401, "sign_in_required")
	expect("app key as token", authCall{method: "GET", path: "/v1/clients", header: native(phone.AppAccess)}, 401, "sign_in_required")
	expect("app key for a chat", authCall{method: "GET", path: "/v1/sessions?inline=1&access=" + phone.AppAccess}, 401, "sign_in_required")
	expect("app key for a change", authCall{method: "DELETE", path: files[1]}, 401, "sign_in_required")

	expect("sign out", authCall{method: "DELETE", path: "/v1/session", header: native(phone.Token)}, 204, "")
	expect("signed out", authCall{method: "GET", path: "/v1/clients", header: native(phone.Token)}, 401, "sign_in_required")
	expect("signed-out app key", authCall{method: "GET", path: files[0]}, 401, "sign_in_required")
	expect("other client", authCall{method: "GET", path: "/v1/clients", header: native(laptop.Token)}, 200, "")

	if err := SetPassword(t.Context(), store, "alice", "a new password"); err != nil {
		t.Fatal(err)
	}
	expect("after a new password", authCall{method: "GET", path: "/v1/clients", header: native(laptop.Token)}, 401, "sign_in_required")
	expect("old password", authCall{method: "POST", path: "/v1/session", body: aliceAccount}, 401, "wrong_credentials")
	if err := SetPassword(t.Context(), store, "nobody", "a new password"); err != ErrAccountNotFound {
		t.Fatal(err)
	}

	// Guessing stops, even for someone who then finds the right password.
	for range maxFailedSignIns {
		_, _ = authCall{method: "POST", path: "/v1/session", body: aliceAccount}.do(t, handler)
	}
	expect("too many guesses", authCall{method: "POST", path: "/v1/session", body: `{"userId":"alice","password":"a new password"}`}, 429, "too_many_sign_ins")
	if err := SetPassword(t.Context(), store, "alice", "another password"); err != nil {
		t.Fatal(err)
	}
	expect("after a reset", authCall{method: "POST", path: "/v1/session", body: `{"userId":"alice","password":"another password"}`}, 200, "alice")

	// Accounts from before passwords stay closed until the operator sets one.
	if err := m.CreateAccount(t.Context(), "older"); err != nil {
		t.Fatal(err)
	}
	expect("no password yet", authCall{method: "POST", path: "/v1/session", body: `{"userId":"older","password":"anything at all"}`}, 403, "password_not_set")
	expect("no password given", authCall{method: "POST", path: "/v1/session", body: `{"userId":"older"}`}, 403, "password_not_set")
}

func TestAccountsNeedTheirPassword(t *testing.T) {
	testAuthentication(t, &memoryStore{records: map[string]Account{}})
}

// Runs against a disposable Redis: KAMI_TEST_REDIS=127.0.0.1:PORT.
func TestAccountsNeedTheirPasswordInRedis(t *testing.T) {
	address := os.Getenv("KAMI_TEST_REDIS")
	if address == "" {
		t.Skip("KAMI_TEST_REDIS is not set")
	}
	store, err := OpenRedis(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	testAuthentication(t, store)
	// Starting a Host saves the account and must keep its password.
	account, err := store.Get(t.Context(), "alice")
	if err != nil || account.PasswordHash == "" {
		t.Fatal(account, err)
	}
	if err := store.Save(t.Context(), "alice", Account{DesiredState: running}); err != nil {
		t.Fatal(err)
	}
	if saved, err := store.Get(t.Context(), "alice"); err != nil || saved.PasswordHash != account.PasswordHash {
		t.Fatal("saving a Host dropped the password", err)
	}
}

func TestOpeningTheAccountKeepsTheBrowserSignedIn(t *testing.T) {
	m := newTestManager(t, "docker", &fakeDriver{}, func(w http.ResponseWriter, r *http.Request) { controlReply(w, r) })
	if err := m.CreateAccount(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	signIn, err := OpenSession(t.Context(), m.Store, "alice")
	if err != nil {
		t.Fatal(err)
	}
	w, _ := authCall{method: "POST", path: "/v1/host/start", header: map[string]string{"Cookie": sessionCookie + "=" + signIn.Token}}.do(t, m.Handler())
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Value != signIn.Token || cookies[0].MaxAge != int(cookieLifetime.Seconds()) || !cookies[0].HttpOnly {
		t.Fatal(w.Code, cookies)
	}
}

func TestHostsNeverSeeTheSession(t *testing.T) {
	m := newTestManager(t, "docker", &fakeDriver{}, func(w http.ResponseWriter, r *http.Request) {
		if controlReply(w, r) {
			return
		}
		if r.Header.Get("Cookie") != "" || r.URL.Query().Has("access") || strings.Contains(r.Header.Get("Authorization"), "secret") {
			t.Error("the session reached the Host", r.Header, r.URL)
		}
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "planted"})
	})
	if err := m.CreateAccount(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	if err := m.Ensure(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	signIn, err := OpenSession(t.Context(), m.Store, "alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []authCall{
		{method: "GET", path: "/v1/sessions", header: map[string]string{"Cookie": sessionCookie + "=" + signIn.Token}},
		{method: "GET", path: "/v1/apps/" + uuid.NewString() + "/assets/" + uuid.NewString() + "/content?inline=1&variant=original&access=" + signIn.AppAccess},
	} {
		w, _ := c.do(t, m.Handler())
		if w.Code != 200 || w.Header().Get("Set-Cookie") != "" {
			t.Fatal(w.Code, w.Header())
		}
	}
}
