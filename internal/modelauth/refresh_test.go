package modelauth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go-bot/internal/credentials"
	"go-bot/thirdparty/openaioauth"
)

const refreshKey = "model/oauth-fixture"

type refreshFixture struct {
	*fixture
	subject  string
	keysDown bool
	started  chan struct{}
	release  chan struct{}
}

// expired signs in, expires the access token and points later requests at an
// endpoint whose refresh answers carry an identity token.
func expired(t *testing.T) *refreshFixture {
	t.Helper()
	f := &refreshFixture{fixture: setup(t), subject: "account-one", started: make(chan struct{}, 1), release: make(chan struct{})}
	f.connected(t)
	grant, err := f.manager.Grant(refreshKey)
	if err != nil {
		t.Fatal(err)
	}
	grant.ExpiresAt = time.Now().Add(-time.Minute)
	if _, err := f.store.ModifyRecord(t.Context(), refreshKey, func(*credentials.Record) (*credentials.Record, error) { return grant.Record(), nil }); err != nil {
		t.Fatal(err)
	}
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	remote := openaioauth.New()
	remote.Issuer = f.manager.Remote.Issuer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/keys" {
			if f.keysDown {
				http.Error(w, "down", http.StatusBadGateway)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "next", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(private.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(private.E)).Bytes())}}})
			return
		}
		f.started <- struct{}{}
		<-f.release
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": remote.Issuer, "aud": "oaiapp_fixture", "sub": f.subject, "exp": time.Now().Add(time.Hour).Unix()})
		token.Header["kid"] = "next"
		signed, _ := token.SignedString(private)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "rotated-access", "refresh_token": "rotated-refresh", "id_token": signed, "token_type": "Bearer", "expires_in": 3600})
	}))
	t.Cleanup(server.Close)
	remote.TokenURL, remote.JWKSURL = server.URL+"/token", server.URL+"/keys"
	f.manager.Remote = remote
	return f
}

func TestCancelledRequestStillSavesRotatedTokens(t *testing.T) {
	f := expired(t)
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { _, err := f.manager.Token(ctx, refreshKey); result <- err }()
	<-f.started
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled request kept waiting for the refresh")
	}
	close(f.release)
	deadline := time.Now().Add(3 * time.Second)
	for {
		grant, err := f.manager.Grant(refreshKey)
		if err != nil {
			t.Fatal(err)
		}
		if grant.RefreshToken == "rotated-refresh" && grant.AccessToken == "rotated-access" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("rotated tokens were lost")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if token, err := f.manager.Token(t.Context(), refreshKey); err != nil || token != "rotated-access" {
		t.Fatal(token, err)
	}
}

func TestRotatedTokensSurviveUnavailableSigningKeys(t *testing.T) {
	f := expired(t)
	before, _ := f.manager.Grant(refreshKey)
	f.keysDown = true
	close(f.release)
	if token, err := f.manager.Token(t.Context(), refreshKey); err != nil || token != "rotated-access" {
		t.Fatal(token, err)
	}
	after, _ := f.manager.Grant(refreshKey)
	if after.RefreshToken != "rotated-refresh" || after.IDToken != before.IDToken {
		t.Fatal("rotation was lost or an unverified identity was saved")
	}
}

func TestRefreshRefusesAnotherAccount(t *testing.T) {
	for _, keysDown := range []bool{false, true} {
		f := expired(t)
		f.subject, f.keysDown = "account-two", keysDown
		close(f.release)
		if _, err := f.manager.Token(t.Context(), refreshKey); err == nil {
			t.Fatal("tokens of another account were accepted, keysDown =", keysDown)
		}
		if grant, _ := f.manager.Grant(refreshKey); grant.AccessToken != "initial-access" {
			t.Fatal("tokens of another account were saved, keysDown =", keysDown)
		}
	}
}
