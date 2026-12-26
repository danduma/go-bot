package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// OAuth describes sign-in with an application the user registered. Kami has no
// shared application, so nobody else can see or withdraw the access.
type OAuth struct {
	Authorize, Token string
	// Redirect overrides the default loopback URI when a provider requires it.
	Redirect string
	// Read and Write are the permissions for looking and for making changes. With
	// Parts, Read has only what every sign-in needs.
	Read, Write []string
	// Parts lets the owner allow some of the account only.
	Parts []Part
	Extra map[string]string
	// SecretOptional is for services that accept applications without a secret.
	SecretOptional bool
}

// RedirectURI is the registered callback for this service. Existing services
// keep their registered localhost address; Spotify requires a loopback IP.
func (s Service) RedirectURI() string {
	if s.OAuth != nil && s.OAuth.Redirect != "" {
		return s.OAuth.Redirect
	}
	return Redirect
}

type Grant struct {
	Access  string    `json:"access"`
	Refresh string    `json:"refresh"`
	Expires time.Time `json:"expires,omitzero"`
	// Write records which set of permissions was granted.
	Write bool   `json:"write"`
	Label string `json:"label"`
	// Scopes are the permissions that the service gave, for an account with Parts.
	Scopes []string `json:"scopes,omitempty"`
	// SignedAt is when the owner last signed in.
	SignedAt time.Time `json:"signedAt,omitzero"`
}

// Rejected reports that the grant itself is no longer valid.
type Rejected struct{ Service string }

func (e *Rejected) Error() string { return e.Service + " needs you to sign in again" }

func (s Service) fill(address string, values map[string]string) string {
	tenant := values["tenant"]
	if tenant == "" {
		tenant = "common"
	}
	return strings.ReplaceAll(address, "{tenant}", url.PathEscape(tenant))
}

// SignIn returns the page where the user approves scopes.
func (s Service) SignIn(values map[string]string, redirect, state, challenge string, scopes []string) string {
	query := url.Values{"client_id": {values["clientId"]}, "response_type": {"code"}, "redirect_uri": {redirect}, "state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}
	if len(scopes) > 0 {
		query.Set("scope", strings.Join(scopes, " "))
	}
	for key, value := range s.OAuth.Extra {
		query.Set(key, value)
	}
	return s.fill(s.OAuth.Authorize, values) + "?" + query.Encode()
}

func (s Service) Exchange(ctx context.Context, transport http.RoundTripper, values map[string]string, code, verifier, redirect string) (Grant, error) {
	return s.token(ctx, transport, values, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect}})
}

// Renew returns old with a new access token. Some services replace the refresh
// token too, so the result must be saved before anything else is renewed.
func (s Service) Renew(ctx context.Context, transport http.RoundTripper, values map[string]string, old Grant) (Grant, error) {
	next, err := s.token(ctx, transport, values, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {old.Refresh}})
	if err != nil {
		return old, err
	}
	next.Write, next.Label, next.SignedAt = old.Write, old.Label, old.SignedAt
	// The owner may have taken back a permission at the service.
	if len(next.Scopes) == 0 {
		next.Scopes = old.Scopes
	}
	if next.Refresh == "" {
		next.Refresh = old.Refresh
	}
	return next, nil
}

func (s Service) token(ctx context.Context, transport http.RoundTripper, values map[string]string, form url.Values) (Grant, error) {
	form.Set("client_id", values["clientId"])
	if values["clientSecret"] != "" {
		form.Set("client_secret", values["clientSecret"])
	}
	req, err := http.NewRequestWithContext(ctx, "POST", s.fill(s.OAuth.Token, values), strings.NewReader(form.Encode()))
	if err != nil {
		return Grant{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	client := http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return Grant{}, errors.New("could not reach " + s.Name)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return Grant{}, errors.New("could not reach " + s.Name)
	}
	var answer struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int64  `json:"expires_in"`
		Scope   string `json:"scope"`
		Error   any    `json:"error"`
	}
	_ = json.Unmarshal(body, &answer)
	if res.StatusCode != 200 || answer.Access == "" {
		if answer.Error == "invalid_grant" {
			return Grant{}, &Rejected{s.Name}
		}
		return Grant{}, &Error{Service: s.Name, Status: res.StatusCode, Detail: detail(body)}
	}
	grant := Grant{Access: answer.Access, Refresh: answer.Refresh}
	if len(s.OAuth.Parts) > 0 {
		grant.Scopes = strings.Fields(answer.Scope)
	}
	if answer.Expires > 0 {
		grant.Expires = time.Now().UTC().Add(time.Duration(answer.Expires) * time.Second)
	}
	return grant, nil
}
