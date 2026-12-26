package accounts

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestSpotifyPKCE(t *testing.T) {
	s, ok := Find("spotify")
	if !ok {
		t.Fatal("Spotify is missing from the catalog")
	}
	if len(s.Fields) != 1 || s.Fields[0].ID != "clientId" || s.Fields[0].Default != "" || !s.OAuth.SecretOptional {
		t.Fatal("Spotify must use only the owner's client ID")
	}
	values := map[string]string{"clientId": "owner-client"}
	redirect := s.RedirectURI()
	if redirect != "http://127.0.0.1:47215/callback" {
		t.Fatal(redirect)
	}
	for _, write := range []bool{false, true} {
		u, err := url.Parse(s.SignIn(values, redirect, "state", "challenge", s.Scopes(write, nil, nil)))
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		if u.Scheme != "https" || u.Host != "accounts.spotify.com" || u.Path != "/authorize" || q.Get("client_id") != "owner-client" || q.Get("response_type") != "code" || q.Get("state") != "state" || q.Get("code_challenge") != "challenge" || q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != redirect {
			t.Fatal(u)
		}
		scopes := strings.Fields(q.Get("scope"))
		for _, scope := range []string{"user-library-read", "user-top-read", "playlist-read-private"} {
			if !slices.Contains(scopes, scope) {
				t.Fatal("missing read scope", scope)
			}
		}
		if slices.Contains(scopes, "playlist-modify-private") != write || slices.Contains(scopes, "playlist-modify-public") {
			t.Fatal("unexpected write scopes", scopes)
		}
	}
	calls := 0
	transport := handler(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "POST" || r.URL.String() != "https://accounts.spotify.com/api/token" || r.Header.Get("Authorization") != "" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Fatal(r)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("client_id") != "owner-client" || r.Form.Has("client_secret") {
			t.Fatal(r.Form)
		}
		if calls == 1 {
			if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "code" || r.Form.Get("code_verifier") != "verifier" || r.Form.Get("redirect_uri") != redirect {
				t.Fatal(r.Form)
			}
			io.WriteString(w, `{"access_token":"access","refresh_token":"refresh","expires_in":3600}`)
		} else {
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh" {
				t.Fatal(r.Form)
			}
			io.WriteString(w, `{"access_token":"renewed","expires_in":3600}`)
		}
	})
	g, err := s.Exchange(t.Context(), transport, values, "code", "verifier", redirect)
	if err != nil || g.Access != "access" || g.Refresh != "refresh" || g.Expires.IsZero() {
		t.Fatalf("%+v %v", g, err)
	}
	g.Write, g.Label = true, "Owner"
	g, err = s.Renew(t.Context(), transport, values, g)
	if err != nil || g.Access != "renewed" || g.Refresh != "refresh" || !g.Write || g.Label != "Owner" || calls != 2 {
		t.Fatalf("%+v %v calls=%d", g, err, calls)
	}
	google, _ := Find("google")
	if google.RedirectURI() != Redirect {
		t.Fatal("changed Google's redirect")
	}
}

func TestSpotifyMetadata(t *testing.T) {
	c := connect(t, "spotify", nil, map[string]string{
		"GET api.spotify.com/v1/me?":                 `{"account_id":"owner","id":"profile-id","display_name":"Owner"}`,
		"GET api.spotify.com/v1/me/tracks?":          `{"items":[{"added_at":"2026-12-01T12:00:00Z","track":{"id":"one","name":"Fixture One","artists":[{"name":"Artist A"},{"name":"Artist B"}],"album":{"name":"Album A"},"external_urls":{"spotify":"https://open.spotify.com/track/one"}}},{"track":null}],"next":"https://api.spotify.com/v1/me/tracks?offset=1&limit=50"}`,
		"GET api.spotify.com/v1/me/tracks?|offset=1": `{"items":[{"added_at":"2026-11-01T12:00:00Z","track":{"id":"two","name":"Fixture Two"}}],"next":null}`,
		"GET api.spotify.com/v1/me/top/tracks?":      `{"items":[{"id":"one","name":"Fixture One","artists":[{"name":"Artist A"}]}],"next":null}`,
	})
	label, err := c.Service.Whoami(t.Context(), c)
	if err != nil || label != "owner" {
		t.Fatalf("%q %v", label, err)
	}
	items := collect(t, c, "library")
	if len(items) != 2 || items[0].ID != "one" || items[0].Title != "Fixture One" || items[0].Author != "Artist A, Artist B" || !strings.Contains(items[0].Text, "Album A") || items[0].URL != "https://open.spotify.com/track/one" || items[0].At.IsZero() || items[0].Version == "" {
		t.Fatalf("%+v", items)
	}
	if top := collect(t, c, "top"); len(top) != 1 || top[0].ID != "one" {
		t.Fatalf("%+v", top)
	}
	stop := errors.New("stop")
	if err := c.Service.Sources[0].List(t.Context(), c, func(Item) error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
}

func TestSpotifyPlaylistPolicy(t *testing.T) {
	s, ok := Find("spotify")
	if !ok {
		t.Fatal("Spotify missing")
	}
	for _, tt := range []struct {
		method, path, body string
		read, undo         bool
	}{
		{"GET", "/me/tracks", "", true, false},
		{"GET", "/me/top/tracks", "", true, false},
		{"GET", "/search?q=fixture&type=track&limit=10", "", true, false},
		{"POST", "/me/playlists", `{"name":"Fixture","public":false}`, false, true},
		{"POST", "/me/playlists", `{"name":"Fixture","public":false,"collaborative":false,"description":"Test"}`, false, true},
		{"POST", "/me/playlists", `{"name":"Fixture"}`, false, false},
		{"POST", "/me/playlists", `{"name":"Fixture","public":true}`, false, false},
		{"POST", "/me/playlists", `{"name":"Fixture","public":false,"collaborative":true}`, false, false},
		{"POST", "/me/playlists", `{"name":"Fixture","public":"false"}`, false, false},
		{"POST", "/me/playlists", `{"name":"Fixture","public":false,"extra":true}`, false, false},
		{"POST", "/playlists/fixture/items", `{"uris":["spotify:track:one"]}`, false, true},
		{"DELETE", "/playlists/fixture/items", `{"items":[{"uri":"spotify:track:one"}]}`, false, false},
		{"DELETE", "/me/library?uris=spotify:playlist:fixture", "", false, false},
		{"PUT", "/playlists/fixture", `{"public":true}`, false, false},
		{"PUT", "/me/player/play", `{}`, false, false},
	} {
		in := Request{Method: tt.method, URL: "https://api.spotify.com/v1" + tt.path, Body: []byte(tt.body)}
		if s.ReadsOnly(in) != tt.read || s.Reversible(in) != tt.undo {
			t.Errorf("%s %s %s: read=%v undo=%v", tt.method, tt.path, tt.body, s.ReadsOnly(in), s.Reversible(in))
		}
	}
	// Exercise the generic signed request path used by the connector tool.
	c := &Client{Service: s, Token: func(context.Context, string) (string, error) { return "fixture-access", nil }}
	c.Transport = handler(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-access" {
			t.Fatal("missing account authorization")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/search":
			if r.URL.Query().Get("q") != "fixture" || r.URL.Query().Get("type") != "track" {
				t.Fatal(r.URL)
			}
			io.WriteString(w, `{"tracks":{"items":[{"id":"one","uri":"spotify:track:one","name":"Fixture One"}]}}`)
		case "POST /v1/me/playlists":
			w.WriteHeader(201)
			io.WriteString(w, `{"id":"fixture","public":false}`)
		case "POST /v1/playlists/fixture/items":
			w.WriteHeader(201)
			io.WriteString(w, `{"snapshot_id":"fixture-snapshot"}`)
		default:
			t.Fatal("unexpected provider call", r.Method, r.URL)
		}
	})
	for _, in := range []Request{
		{Method: "GET", URL: "https://api.spotify.com/v1/search", Query: url.Values{"q": {"fixture"}, "type": {"track"}, "limit": {"10"}}},
		{Method: "POST", URL: "https://api.spotify.com/v1/me/playlists", Body: []byte(`{"name":"Fixture","public":false}`)},
		{Method: "POST", URL: "https://api.spotify.com/v1/playlists/fixture/items", Body: []byte(`{"uris":["spotify:track:one"]}`)},
	} {
		out, err := c.Do(t.Context(), in)
		if err != nil || out.Status >= 300 {
			t.Fatalf("%+v %v", out, err)
		}
	}
}
