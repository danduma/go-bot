package connectors

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"kami/internal/authorization"
	"kami/thirdparty/accounts"
)

func TestSpotifySignInUsesNumericLoopbackAndOwnerPermissions(t *testing.T) {
	f := newFixture(t)
	if _, err := f.Add(t.Context(), Input{Service: "spotify"}); err == nil {
		t.Fatal("missing owner client ID was accepted")
	}
	var changes atomic.Int32
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Host + r.URL.Path {
		case "accounts.spotify.com/api/token":
			_ = r.ParseForm()
			if r.Form.Get("client_id") != "fixture-client" || r.Form.Get("redirect_uri") != "http://127.0.0.1:47215/callback" || r.Form.Get("code_verifier") == "" || r.Form.Has("client_secret") {
				t.Error("incorrect PKCE exchange", r.Form)
			}
			io.WriteString(w, `{"access_token":"fixture-access","refresh_token":"fixture-refresh","expires_in":3600}`)
		case "api.spotify.com/v1/me":
			io.WriteString(w, `{"account_id":"fixture-owner","id":"fixture-profile","display_name":"Owner"}`)
		case "api.spotify.com/v1/me/tracks", "api.spotify.com/v1/me/top/tracks":
			if r.Method != "GET" {
				t.Error("metadata must be read-only", r.Method)
			}
			io.WriteString(w, `{"items":[],"next":null}`)
		case "api.spotify.com/v1/me/playlists", "api.spotify.com/v1/playlists/fixture/items":
			if r.Method != "POST" {
				t.Error("unexpected playlist method", r.Method)
			}
			changes.Add(1)
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"id":"fixture","snapshot_id":"fixture-snapshot"}`)
		default:
			t.Error("unexpected provider endpoint", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	c, err := f.Add(t.Context(), Input{Service: "spotify", Values: map[string]string{"clientId": "fixture-client"}})
	if err != nil || c.Access != ReadOnly || c.Method != App || c.Shell {
		t.Fatalf("%+v %v", c, err)
	}
	for _, access := range []string{ReadOnly, Ask, Write} {
		write := access != ReadOnly
		if write {
			if _, err := f.Update(t.Context(), c.ID, Input{Access: &access}); err != nil {
				t.Fatal(err)
			}
		}
		_, err := f.authorization.Begin(t.Context(), record(c.ID), "browser", authorization.Interaction{Prompt: func(_ context.Context, p authorization.Prompt) (string, error) {
			u, err := url.Parse(p.Loopback.AuthorizationURL)
			if err != nil {
				return "", err
			}
			q := u.Query()
			if p.Loopback.RedirectURI != "http://127.0.0.1:47215/callback" || q.Get("redirect_uri") != p.Loopback.RedirectURI || strings.Contains(q.Get("scope"), "playlist-modify-private") != write {
				t.Error("wrong redirect or permissions", p, q)
			}
			return p.Loopback.RedirectURI + "?" + url.Values{"state": {q.Get("state")}, "code": {"fixture-code"}}.Encode(), nil
		}})
		if err != nil {
			t.Fatal(err)
		}
		grant, err := f.grant(c.ID)
		if err != nil || grant.Write != write || grant.Label != "fixture-owner" {
			t.Fatalf("%+v %v", grant, err)
		}
		call := apiTool{tool{f.Service, Scope{All: true}}}
		before := changes.Load()
		_, err = call.Execute(t.Context(), json.RawMessage(`{"connection":"spotify","method":"POST","url":"https://api.spotify.com/v1/me/playlists","body":{"name":"Fixture","public":false}}`))
		if (err == nil) != write {
			t.Fatalf("private playlist access=%s: %v", access, err)
		}
		want := before
		if write {
			want++
		}
		if changes.Load() != want {
			t.Fatal("read-only request reached Spotify, or reversible creation did not")
		}
		if access == Ask {
			before = changes.Load()
			_, err = call.Execute(t.Context(), json.RawMessage(`{"connection":"spotify","method":"POST","url":"https://api.spotify.com/v1/playlists/fixture/items","body":{"uris":["spotify:track:one"]}}`))
			if err != nil || changes.Load() != before+1 {
				t.Fatal("reversible addition asked for approval", err)
			}
			before = changes.Load()
			_, err = call.Execute(t.Context(), json.RawMessage(`{"connection":"spotify","method":"POST","url":"https://api.spotify.com/v1/me/playlists","body":{"name":"Fixture","public":true}}`))
			if err == nil || changes.Load() != before {
				t.Fatal("public creation bypassed approval")
			}
			shared := apiTool{tool{f.Service, Scope{All: true, ReadOnly: true}}}
			_, err = shared.Execute(t.Context(), json.RawMessage(`{"connection":"spotify","method":"POST","url":"https://api.spotify.com/v1/me/playlists","body":{"name":"Fixture","public":false}}`))
			if err == nil || changes.Load() != before {
				t.Fatal("shared session changed the owner's account")
			}
		}
	}
}

func TestSpotifyCallbackKeepsStateAndProviderBoundary(t *testing.T) {
	s, _ := accounts.Find("spotify")
	for _, tt := range []struct {
		address string
		valid   bool
	}{
		{"http://127.0.0.1:47215/callback?code=fixture&state=expected", true},
		{"http://localhost:47215/callback?code=fixture&state=expected", false},
		{"http://127.0.0.1:47215/callback?code=fixture&state=wrong", false},
		{"http://127.0.0.1:47215/callback?code=fixture&state=expected&state=wrong", false},
		{"http://127.0.0.1:47215/other?code=fixture&state=expected", false},
	} {
		_, err := callback(tt.address, "expected", s.RedirectURI())
		if (err == nil) != tt.valid {
			t.Errorf("%s: %v", tt.address, err)
		}
	}
	if _, err := callback(accounts.Redirect+"?code=fixture&state=expected", "expected", accounts.Redirect); err != nil {
		t.Fatal("existing callback changed", err)
	}
}
