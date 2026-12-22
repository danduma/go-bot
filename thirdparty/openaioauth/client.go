// Package openaioauth implements OpenAI's public ChatGPT plan OAuth protocol.
// Credential persistence and user interaction belong to the Host.
package openaioauth

import (
	"context"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const Issuer = "https://auth.openai.com"
const Resource = "https://api.openai.com/v1"
const RedirectURI = "http://127.0.0.1:8083/auth/callback"
const PlanScope = "chatgpt.tokens.use.direct"
const Scopes = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"

type Client struct {
	HTTP                                               *http.Client
	Issuer, AuthorizeURL, TokenURL, JWKSURL, ModelsURL string
	mu                                                 sync.Mutex
	keys                                               map[string]*rsa.PublicKey
	loaded                                             time.Time
}

func New() *Client {
	return &Client{HTTP: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, Issuer: Issuer, AuthorizeURL: Issuer + "/api/accounts/authorize", TokenURL: Issuer + "/api/accounts/oauth/token", JWKSURL: Issuer + "/.well-known/jwks.json", ModelsURL: Resource + "/models"}
}

type Error struct {
	Code   string
	Status int
}

func (e *Error) Error() string {
	switch e.Code {
	case "invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused":
		return "ChatGPT authorization expired. Sign in again."
	case "access_denied":
		return "ChatGPT authorization was declined."
	default:
		return "Could not complete the ChatGPT request. Try again."
	}
}
func TerminalRefresh(err error) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Code {
	case "invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused":
		return true
	}
	return false
}
func (c *Client) request(ctx context.Context, method, endpoint string, form url.Values, bearer string, output any) error {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	client := *c.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return errors.New("Could not reach OpenAI. Try again.")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return errors.New("Could not read the OpenAI response.")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var wire struct {
			Error json.RawMessage `json:"error"`
		}
		_ = json.Unmarshal(data, &wire)
		var code string
		if json.Unmarshal(wire.Error, &code) != nil {
			var detail struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(wire.Error, &detail)
			code = detail.Code
		}
		return &Error{Code: code, Status: res.StatusCode}
	}
	if json.Unmarshal(data, output) != nil {
		return errors.New("OpenAI returned an invalid response.")
	}
	return nil
}

type Token struct {
	AccessToken  string  `json:"access_token"`
	RefreshToken string  `json:"refresh_token"`
	IDToken      string  `json:"id_token"`
	TokenType    string  `json:"token_type"`
	ExpiresIn    int64   `json:"expires_in"`
	Scope        *string `json:"scope"`
}

func (c *Client) token(ctx context.Context, form url.Values) (Token, error) {
	var t Token
	if err := c.request(ctx, http.MethodPost, c.TokenURL, form, "", &t); err != nil {
		return t, err
	}
	if t.AccessToken == "" || !strings.EqualFold(t.TokenType, "Bearer") || t.ExpiresIn <= 0 || t.ExpiresIn > 31536000 || strings.ContainsAny(t.AccessToken+t.RefreshToken, "\r\n\x00") {
		return Token{}, errors.New("OpenAI returned invalid credentials.")
	}
	return t, nil
}
func (c *Client) Exchange(ctx context.Context, clientID, code, verifier, redirect string) (Token, error) {
	return c.token(ctx, url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect}, "resource": {Resource}})
}
func (c *Client) Refresh(ctx context.Context, clientID, refresh string) (Token, error) {
	return c.token(ctx, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {refresh}, "resource": {Resource}})
}

type Identity struct {
	jwt.RegisteredClaims
	Email string `json:"email"`
	Nonce string `json:"nonce"`
}

// ErrKeysUnavailable means that the signing keys could not be read, so an
// identity was neither confirmed nor refuted.
var ErrKeysUnavailable = errors.New("OpenAI signing keys are unavailable")

func (c *Client) ValidateIdentity(ctx context.Context, raw, clientID, nonce, subject string) (Identity, error) {
	var identity Identity
	options := []jwt.ParserOption{jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(c.Issuer), jwt.WithAudience(clientID), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(30 * time.Second)}
	_, err := jwt.ParseWithClaims(raw, &identity, func(token *jwt.Token) (any, error) {
		kid, _ := token.Header["kid"].(string)
		return c.key(ctx, kid)
	}, options...)
	unavailable := errors.Is(err, ErrKeysUnavailable)
	if unavailable {
		// The claims still have to describe this account without a signature.
		err = jwt.NewValidator(options...).Validate(&identity)
	}
	if err != nil || identity.Subject == "" || (nonce != "" && subtle.ConstantTimeCompare([]byte(identity.Nonce), []byte(nonce)) != 1) || (subject != "" && identity.Subject != subject) {
		return Identity{}, errors.New("Could not verify the ChatGPT account. Start authorization again.")
	}
	if unavailable {
		return Identity{}, ErrKeysUnavailable
	}
	return identity, nil
}
func (c *Client) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.keys != nil && time.Since(c.loaded) < 5*time.Minute {
		if key := c.keys[kid]; key != nil {
			return key, nil
		}
		if time.Since(c.loaded) < time.Minute {
			return nil, fmt.Errorf("%w: unknown key and the list was read recently", ErrKeysUnavailable)
		}
	}
	var wire struct {
		Keys []struct{ Kty, Kid, N, E, Alg, Use string } `json:"keys"`
	}
	if err := c.request(ctx, http.MethodGet, c.JWKSURL, nil, "", &wire); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrKeysUnavailable, err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range wire.Keys {
		if k.Kty != "RSA" || (k.Alg != "" && k.Alg != "RS256") || (k.Use != "" && k.Use != "sig") {
			continue
		}
		n, e := decodeInt(k.N), decodeInt(k.E)
		if n == nil || e == nil || !e.IsInt64() || e.Int64() < 3 || e.Int64() > 1<<31-1 || n.BitLen() < 2048 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: n, E: int(e.Int64())}
	}
	c.keys, c.loaded = keys, time.Now()
	if key := keys[kid]; key != nil {
		return key, nil
	}
	return nil, fmt.Errorf("unknown OpenAI signing key")
}
func decodeInt(s string) *big.Int {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil
	}
	return new(big.Int).SetBytes(b)
}

type Model struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Visibility  string `json:"visibility"`
}

func (c *Client) Models(ctx context.Context, token string) ([]Model, error) {
	var wire struct {
		Models []Model `json:"models"`
	}
	if err := c.request(ctx, http.MethodGet, c.ModelsURL, nil, token, &wire); err != nil {
		return nil, err
	}
	out := []Model{}
	for _, m := range wire.Models {
		if m.Visibility == "list" && m.Slug != "" {
			out = append(out, m)
		}
	}
	return out, nil
}
