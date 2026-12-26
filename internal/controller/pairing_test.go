package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"
)

func (s *memoryStore) SavePairing(_ context.Context, key string, pairing Pairing, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pairings == nil {
		s.pairings = map[string]Pairing{}
	}
	s.pairings[key] = pairing
	return nil
}

func (s *memoryStore) TakePairing(_ context.Context, key string) (Pairing, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pairing, ok := s.pairings[key]
	if !ok {
		return Pairing{}, errPairingNotFound
	}
	delete(s.pairings, key)
	return pairing, nil
}

func testPairing(t *testing.T, store AccountStore) {
	m := &Manager{Store: store}
	handler := m.Handler()
	hash, err := hashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(t.Context(), "pairing-user", Account{DesiredState: stopped, PasswordHash: hash}); err != nil {
		t.Fatal(err)
	}
	open := func() SignIn {
		t.Helper()
		signIn, err := OpenSession(t.Context(), store, "pairing-user")
		if err != nil {
			t.Fatal(err)
		}
		return signIn
	}
	issue := func(header map[string]string) string {
		t.Helper()
		w, _ := authCall{method: "POST", path: "/v1/pairings", body: "{}", header: header}.do(t, handler)
		var reply map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || w.Code != 200 || len(reply) != 2 || len(reply["code"]) < 26 {
			t.Fatal(w.Code, w.Body, err)
		}
		expires, err := time.Parse(time.RFC3339, reply["expiresAt"])
		if left := time.Until(expires); err != nil || left <= 4*time.Minute || left > pairingLifetime {
			t.Fatal(reply["expiresAt"], err)
		}
		return reply["code"]
	}
	redeem := func(code string) (int, SignIn) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"code": code})
		w, signIn := authCall{method: "POST", path: "/v1/pairings/redeem", body: string(body), header: native("")}.do(t, handler)
		return w.Code, signIn
	}

	laptop := open()
	browser := map[string]string{"Cookie": sessionCookie + "=" + laptop.Token, "Origin": "http://127.0.0.1:8080"}
	code := issue(browser)
	status, phone := redeem(code)
	if status != 200 || phone.UserID != "pairing-user" || phone.Token == "" || phone.Token == laptop.Token || phone.AppAccess == "" {
		t.Fatal(status, phone)
	}
	if w, _ := (authCall{method: "GET", path: "/v1/clients", header: native(phone.Token)}).do(t, handler); w.Code != 200 {
		t.Fatal("the phone's session does not work", w.Code, w.Body)
	}
	if status, again := redeem(code); status != 410 || again.Token != "" {
		t.Fatal("replayed", status)
	}

	// Two clients racing for one code: exactly one gets in.
	code = issue(browser)
	results := make([]int, 8)
	var wait sync.WaitGroup
	for i := range results {
		wait.Go(func() { results[i], _ = redeem(code) })
	}
	wait.Wait()
	opened := 0
	for _, status := range results {
		if status == 200 {
			opened++
		} else if status != 410 {
			t.Fatal(results)
		}
	}
	if opened != 1 {
		t.Fatal(results)
	}

	for name, c := range map[string]struct {
		call authCall
		code int
	}{
		"signed out":     {authCall{method: "POST", path: "/v1/pairings", body: "{}"}, 401},
		"app key":        {authCall{method: "POST", path: "/v1/pairings", body: "{}", header: native(laptop.AppAccess)}, 401},
		"another origin": {authCall{method: "POST", path: "/v1/pairings", body: "{}", header: map[string]string{"Cookie": browser["Cookie"], "Origin": "https://evil.example"}}, 403},
		"read":           {authCall{method: "GET", path: "/v1/pairings", header: browser}, 405},
		"no code":        {authCall{method: "POST", path: "/v1/pairings/redeem", body: "{}"}, 400},
		"made up":        {authCall{method: "POST", path: "/v1/pairings/redeem", body: `{"code":"made-up"}`}, 410},
	} {
		if w, _ := c.call.do(t, handler); w.Code != c.code {
			t.Fatal(name, w.Code, w.Body)
		}
	}

	// Signing out the client that made a code ends it; the paired phone stays.
	code = issue(browser)
	if err := CloseSession(t.Context(), store, laptop.Token); err != nil {
		t.Fatal(err)
	}
	if status, _ := redeem(code); status != 410 {
		t.Fatal("code outlived its session", status)
	}
	if w, _ := (authCall{method: "GET", path: "/v1/clients", header: native(phone.Token)}).do(t, handler); w.Code != http.StatusOK {
		t.Fatal("signing out the laptop signed out the phone", w.Code)
	}
	code = issue(native(phone.Token))
	if err := SetPassword(t.Context(), store, "pairing-user", "a new password"); err != nil {
		t.Fatal(err)
	}
	if status, _ := redeem(code); status != 410 {
		t.Fatal("code outlived the password", status)
	}
}

func TestPairingSignsInOneMoreClientOnce(t *testing.T) {
	testPairing(t, &memoryStore{records: map[string]Account{}})
}

// Runs against a disposable Redis: KAMI_TEST_REDIS=127.0.0.1:PORT.
func TestPairingInRedis(t *testing.T) {
	address := os.Getenv("KAMI_TEST_REDIS")
	if address == "" {
		t.Skip("KAMI_TEST_REDIS is not set")
	}
	store, err := OpenRedis(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	testPairing(t, store)
	if err := store.SavePairing(t.Context(), "short", Pairing{User: "pairing-user"}, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := store.TakePairing(t.Context(), "short"); err != errPairingNotFound {
		t.Fatal("expired code was accepted", err)
	}
}
