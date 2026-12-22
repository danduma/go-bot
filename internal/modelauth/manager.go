package modelauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go-bot/internal/authorization"
	"go-bot/internal/credentials"
	"go-bot/thirdparty/openaioauth"
)

type Manager struct {
	store   *credentials.Store
	service *authorization.Service
	Remote  *openaioauth.Client
	mu      sync.Mutex
	flows   map[string]func()
}

func New(store *credentials.Store, service *authorization.Service, remote *openaioauth.Client) *Manager {
	if remote == nil {
		remote = openaioauth.New()
	}
	return &Manager{store: store, service: service, Remote: remote, flows: map[string]func(){}}
}
func (s *Manager) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, release := range s.flows {
		release()
	}
	s.flows = map[string]func(){}
}
func (s *Manager) Remove(ctx context.Context, key string) error {
	if _, err := s.service.CancelAndWait(ctx, key); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if release := s.flows[key]; release != nil {
		release()
		delete(s.flows, key)
	}
	return nil
}
func randomValue() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func (s *Manager) EnsureFlow(key, hostID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flows[key] != nil {
		return nil
	}
	// The service admits one run per key. Retain only an uncommitted issued
	// client ID across an expired-code retry; never persist an unverified identity.
	pendingClientID := ""
	release, err := s.service.Register(authorization.Flow{Key: key, Label: "ChatGPT", Methods: []authorization.Method{{ID: "chatgpt", Label: "Continue with ChatGPT"}}, Run: func(session *authorization.Session) error { return s.authorize(session, hostID, &pendingClientID) }, Inspect: func(context.Context) (authorization.AccountState, error) {
		g, e := s.Grant(key)
		return authorization.AccountState{Configured: g.AccessToken != "", AccountLabel: g.Label()}, e
	}, Disconnect: func(ctx context.Context) error { return s.Disconnect(ctx, key) }})
	if err == nil {
		s.flows[key] = release
	}
	return err
}

// SignInWindow leaves time for passwords, 2FA and pasting the callback by hand.
const SignInWindow = 15 * time.Minute

func (s *Manager) authorize(session *authorization.Session, hostID string, pendingClientID *string) error {
	ctx, cancel := context.WithTimeout(session.Context, SignInWindow)
	defer cancel()
	old, err := s.Grant(session.Key)
	if err != nil {
		return err
	}
	state, nonce, verifier := randomValue(), randomValue(), randomValue()
	digest := sha256.Sum256([]byte(verifier))
	clientID := old.ClientID
	if clientID == "" {
		clientID = *pendingClientID
	}
	if clientID == "" {
		clientID = "dynamic_agent_client"
	}
	login, err := url.Parse(s.Remote.AuthorizeURL)
	if err != nil {
		return err
	}
	query := url.Values{"client_id": {clientID}, "ext_agent_host_id": {hostID}, "response_type": {"code"}, "redirect_uri": {openaioauth.RedirectURI}, "scope": {openaioauth.Scopes}, "resource": {openaioauth.Resource}, "state": {state}, "nonce": {nonce}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}}
	if clientID == "dynamic_agent_client" {
		query.Set("agent_name_hint", "Go Bot")
	} else if old.Email != "" {
		query.Set("login_hint", old.Email)
	}
	// Only an explicit request to enable plan usage repeats consent.
	if old.Status() == "permission_required" {
		query.Set("prompt", "consent")
	}
	login.RawQuery = query.Encode()
	answer, err := session.Prompt(ctx, authorization.Prompt{Kind: "text", Message: "Sign in to ChatGPT in your browser, then submit the complete callback URL.", Placeholder: openaioauth.RedirectURI + "?code=…&state=…", Loopback: &authorization.Loopback{AuthorizationURL: login.String(), RedirectURI: openaioauth.RedirectURI, State: state}})
	if err != nil {
		return err
	}
	expectedClientID := clientID
	if expectedClientID == "dynamic_agent_client" {
		expectedClientID = ""
	}
	code, issued, err := validateCallback(answer, state, expectedClientID)
	if err != nil {
		return err
	}
	if old.ClientID == "" {
		*pendingClientID = issued
	}
	token, err := s.Remote.Exchange(ctx, issued, code, verifier, openaioauth.RedirectURI)
	if err != nil {
		var remote *openaioauth.Error
		if errors.As(err, &remote) && remote.Code == "invalid_client" {
			*pendingClientID = ""
		}
		return err
	}
	identity, err := s.Remote.ValidateIdentity(ctx, token.IDToken, issued, nonce, old.Subject)
	if err != nil {
		if errors.Is(err, openaioauth.ErrKeysUnavailable) {
			return errors.New("Could not reach OpenAI. Try again.")
		}
		return err
	}
	scopes := []string{}
	if token.Scope != nil {
		scopes = strings.Fields(*token.Scope)
	}
	next := Grant{Provider: Provider, Issuer: s.Remote.Issuer, ClientID: issued, Subject: identity.Subject, Email: identity.Email, AccessToken: token.AccessToken, RefreshToken: token.RefreshToken, IDToken: token.IDToken, TokenType: "Bearer", ExpiresAt: time.Now().UTC().Add(time.Duration(token.ExpiresIn) * time.Second), Scopes: scopes}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := session.Commit(next.Record()); err != nil {
		return err
	}
	*pendingClientID = ""
	return nil
}
func validateCallback(raw, state, clientID string) (string, string, error) {
	fail := errors.New("Invalid ChatGPT callback. Start authorization again.")
	value, err := url.Parse(raw)
	expected, _ := url.Parse(openaioauth.RedirectURI)
	if err != nil || value.Scheme != expected.Scheme || value.Host != expected.Host || value.EscapedPath() != expected.EscapedPath() || value.User != nil || value.Fragment != "" {
		return "", "", fail
	}
	query, err := url.ParseQuery(value.RawQuery)
	if err != nil || len(query["state"]) != 1 || subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) != 1 {
		return "", "", fail
	}
	if len(query["error"]) > 0 {
		if len(query["error"]) == 1 && query.Get("error") == "access_denied" && len(query["code"]) == 0 {
			return "", "", &openaioauth.Error{Code: "access_denied"}
		}
		return "", "", fail
	}
	if len(query["code"]) != 1 || query.Get("code") == "" || len(query["client_id"]) > 1 {
		return "", "", fail
	}
	issued := query.Get("client_id")
	if clientID != "" {
		if issued != "" && issued != clientID {
			return "", "", fail
		}
		issued = clientID
	}
	if issued == "" || issued == "dynamic_agent_client" || len(issued) > 512 || strings.ContainsAny(issued, "\r\n\x00") {
		return "", "", fail
	}
	return query.Get("code"), issued, nil
}

// refreshTimeout covers the token request, the signing keys and the save.
const refreshTimeout = time.Minute

func (s *Manager) Token(ctx context.Context, key string) (string, error) {
	initial, err := s.Grant(key)
	if err != nil {
		return "", err
	}
	if initial.Status() != "connected" || initial.Issuer != s.Remote.Issuer {
		return "", errors.New("ChatGPT authorization is unavailable. Check model settings.")
	}
	if initial.ExpiresAt.After(time.Now().Add(time.Minute)) || (initial.RefreshToken == "" && initial.ExpiresAt.After(time.Now())) {
		return initial.AccessToken, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// OpenAI may retire the old refresh token as soon as it answers. Finish and
	// save a started refresh even when the model request that needed it stops.
	type result struct {
		token string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		refresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
		defer cancel()
		token, err := s.refresh(refresh, key, initial)
		done <- result{token, err}
	}()
	select {
	case value := <-done:
		return value.token, value.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (s *Manager) refresh(ctx context.Context, key string, initial Grant) (string, error) {
	var renewal error
	record, err := s.store.ModifyRecord(ctx, key, func(record *credentials.Record) (*credentials.Record, error) {
		g, e := Decode(record)
		if e != nil {
			return nil, e
		}
		if g.Status() != "connected" || g.ClientID != initial.ClientID || g.Subject != initial.Subject || g.Issuer != s.Remote.Issuer {
			return nil, errors.New("ChatGPT authorization changed. Check model settings.")
		}
		if g.AccessToken != initial.AccessToken || g.ExpiresAt.After(time.Now().Add(time.Minute)) {
			return nil, nil
		}
		token, e := s.Remote.Refresh(ctx, g.ClientID, g.RefreshToken)
		if e != nil {
			if openaioauth.TerminalRefresh(e) {
				renewal = e
				return g.WithoutTokens().Record(), nil
			}
			return nil, e
		}
		if token.IDToken != "" {
			identity, stop := context.WithTimeout(ctx, 15*time.Second)
			_, e := s.Remote.ValidateIdentity(identity, token.IDToken, g.ClientID, "", g.Subject)
			stop()
			switch {
			case e == nil:
				g.IDToken = token.IDToken
			case errors.Is(e, openaioauth.ErrKeysUnavailable):
				// Keep the last verified identity token with the rotated tokens.
			default:
				return nil, e
			}
		}
		g.AccessToken = token.AccessToken
		g.TokenType = "Bearer"
		g.ExpiresAt = time.Now().UTC().Add(time.Duration(token.ExpiresIn) * time.Second)
		if token.RefreshToken != "" {
			g.RefreshToken = token.RefreshToken
		}
		if token.Scope != nil {
			g.Scopes = strings.Fields(*token.Scope)
		}
		return g.Record(), nil
	})
	if err != nil {
		return "", err
	}
	if renewal != nil {
		return "", renewal
	}
	grant, err := Decode(record)
	if err != nil {
		return "", err
	}
	if grant.Status() != "connected" {
		return "", errors.New("ChatGPT plan permission is missing. Check model settings.")
	}
	return grant.AccessToken, nil
}
func (s *Manager) Models(ctx context.Context, key string) ([]openaioauth.Model, error) {
	token, e := s.Token(ctx, key)
	if e != nil {
		return nil, e
	}
	return s.Remote.Models(ctx, token)
}
func (s *Manager) Transport(base http.RoundTripper, key string) http.RoundTripper {
	if base == nil {
		return nil
	}
	return &transport{s, base, key}
}

type transport struct {
	manager *Manager
	base    http.RoundTripper
	key     string
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	expected := strings.TrimSuffix(t.manager.Remote.ModelsURL, "/models") + "/responses"
	if req.URL.String() != expected {
		return nil, errors.New("ChatGPT credentials cannot be used at this endpoint.")
	}
	token, err := t.manager.Token(req.Context(), t.key)
	if err != nil {
		return nil, err
	}
	clone := req.Clone(req.Context())
	clone.Header = req.Header.Clone()
	clone.Header.Set("Authorization", "Bearer "+token)
	return t.base.RoundTrip(clone)
}
