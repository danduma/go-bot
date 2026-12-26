package connectors

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"kami/internal/authorization"
	"kami/internal/credentials"
	"kami/thirdparty/accounts"
)

// googleAccount is a synthetic Google that lets the owner refuse permissions on its
// page and take them back later.
type googleAccount struct {
	mu      sync.Mutex
	refuse  []string // scopes that the owner unticks at the sign-in
	given   []string
	asked   []string
	token   string
	revoked bool
}

func (g *googleAccount) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.URL.Host == "oauth2.googleapis.com" {
		_ = r.ParseForm()
		if g.revoked {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		if r.Form.Get("grant_type") == "authorization_code" {
			g.given = slices.DeleteFunc(slices.Clone(g.asked), func(s string) bool { return slices.Contains(g.refuse, s) })
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": g.token, "refresh_token": "r", "expires_in": 3600, "scope": strings.Join(g.given, " ")})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+g.token {
		w.WriteHeader(401)
		return
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/userinfo"):
		_, _ = io.WriteString(w, `{"email":"me@example.com"}`)
	case strings.Contains(r.URL.Path, "/calendarList"):
		_, _ = io.WriteString(w, `{"items":[{"id":"me","summary":"Me"}]}`)
	case strings.Contains(r.URL.Path, "/calendar/"):
		_, _ = io.WriteString(w, `{"items":[{"id":"e1","summary":"Synthetic dentist","status":"confirmed","start":{"dateTime":"2030-01-01T10:00:00Z"},"end":{"dateTime":"2030-01-01T11:00:00Z"}}]}`)
	default:
		_, _ = io.WriteString(w, `{}`)
	}
}

func (g *googleAccount) signIn(t *testing.T, f *fixture) error {
	t.Helper()
	_, err := f.authorization.Begin(t.Context(), record("google"), "browser", authorization.Interaction{Prompt: func(_ context.Context, p authorization.Prompt) (string, error) {
		u, err := url.Parse(p.Loopback.AuthorizationURL)
		if err != nil {
			return "", err
		}
		g.mu.Lock()
		g.asked = strings.Fields(u.Query().Get("scope"))
		g.mu.Unlock()
		return u.Query().Get("redirect_uri") + "?" + url.Values{"code": {"c"}, "state": {u.Query().Get("state")}}.Encode(), nil
	}})
	return err
}

func (g *googleAccount) askedFor(word string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.ContainsFunc(g.asked, func(s string) bool { return strings.Contains(s, word) })
}

func newGoogle(t *testing.T, parts ...string) (*fixture, *googleAccount) {
	t.Helper()
	f, g := newFixture(t), &googleAccount{token: "a1"}
	f.web.set(g.serve)
	in := Input{Service: "google", Values: map[string]string{"clientId": "app", "clientSecret": "shh"}}
	if len(parts) > 0 {
		in.Parts = &parts
	}
	if _, err := f.Add(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	return f, g
}

func (f *fixture) google(t *testing.T, method, address string) (string, error) {
	t.Helper()
	for _, tool := range f.Tools(Scope{All: true}) {
		if tool.Spec().Name == "connected_api" {
			return tool.Execute(t.Context(), json.RawMessage(`{"connection":"google","method":"`+method+`","url":"`+address+`"}`))
		}
	}
	t.Fatal("no API tool")
	return "", nil
}

const (
	mailURL     = "https://gmail.googleapis.com/gmail/v1/users/me/labels"
	calendarURL = "https://www.googleapis.com/calendar/v3/users/me/calendarList"
)

func permission(c Connection, id string) Permission {
	for _, p := range c.Permissions {
		if p.ID == id {
			return p
		}
	}
	return Permission{}
}

func TestOnePermissionCanBeAddedAndRemovedWhileTheRestWorks(t *testing.T) {
	f, g := newGoogle(t, "mail")
	if err := g.signIn(t, f); err != nil {
		t.Fatal(err)
	}
	if !g.askedFor("gmail.readonly") || g.askedFor("calendar") || g.askedFor("drive") || g.askedFor("modify") {
		t.Fatal("asked for more than was chosen:", g.asked)
	}
	c, _ := f.get(t, "google")
	if c.Status != Connected || !slices.Equal(c.Index, []string{"mail"}) || !permission(c, "mail").Allowed || permission(c, "calendar").Chosen {
		t.Fatalf("%+v", c)
	}
	if _, err := f.google(t, "GET", mailURL); err != nil {
		t.Fatal(err)
	}
	if _, err := f.google(t, "GET", calendarURL); err == nil || !strings.Contains(err.Error(), `permissions ["calendar"]`) {
		t.Fatal("the agent does not learn how to ask:", err)
	}

	// Ticked in Kami but not yet allowed at Google: mail goes on.
	both := []string{"calendar", "mail"}
	c, err := f.Update(t.Context(), "google", Input{Parts: &both})
	if err != nil || c.Status != Connected || !permission(c, "calendar").Missing || !slices.Equal(c.Index, []string{"mail", "calendar"}) {
		t.Fatalf("%+v %v", c, err)
	}
	if err := f.syncAll(t.Context(), "google"); err != nil {
		t.Fatal("a part that is not allowed yet broke the sync:", err)
	}
	if _, err := f.google(t, "GET", mailURL); err != nil {
		t.Fatal(err)
	}
	if err := g.signIn(t, f); err != nil {
		t.Fatal(err)
	}
	if c = f.synced(t, "google"); permission(c, "calendar").Missing || c.Status != Connected {
		t.Fatalf("%+v", c)
	}
	if out := f.find(t, Scope{All: true}, `{"query":"dentist"}`); !strings.Contains(out, "Synthetic dentist") {
		t.Fatal(out)
	}

	// Taking it away in Kami works at once, although Google still allows it.
	only := []string{"mail"}
	if c, err = f.Update(t.Context(), "google", Input{Parts: &only}); err != nil || c.Status != Connected || !slices.Equal(c.Index, only) {
		t.Fatalf("%+v %v", c, err)
	}
	if out := f.find(t, Scope{All: true}, `{"query":"dentist"}`); strings.Contains(out, "Synthetic dentist") {
		t.Fatal("the copy outlived the permission:", out)
	}
	if _, err := f.google(t, "GET", calendarURL); err == nil {
		t.Fatal("a removed permission still works")
	}
	if _, err := f.google(t, "GET", "https://www.googleapis.com/gmail/../calendar/v3/users/me/calendarList"); err == nil {
		t.Fatal("a crooked address reached a removed permission")
	}
	none := []string{}
	if _, err := f.Update(t.Context(), "google", Input{Parts: &none}); err == nil {
		t.Fatal("a connection without any permission was accepted")
	}
}

func TestPermissionsRefusedOrTakenBackAtTheService(t *testing.T) {
	f, g := newGoogle(t, "mail", "calendar")
	calendar := "https://www.googleapis.com/auth/calendar.readonly"
	g.refuse = []string{calendar}
	if err := g.signIn(t, f); err != nil {
		t.Fatal(err)
	}
	c, _ := f.get(t, "google")
	if c.Status != Connected || !permission(c, "mail").Allowed || !permission(c, "calendar").Missing {
		t.Fatalf("%+v", c)
	}
	// Nothing allowed is a failed sign-in, which keeps what worked before.
	g.refuse = append(g.refuse, "https://www.googleapis.com/auth/gmail.readonly")
	if err := g.signIn(t, f); err == nil {
		t.Fatal("a sign-in without any permission succeeded")
	}
	if _, err := f.google(t, "GET", mailURL); err != nil {
		t.Fatal(err)
	}
	g.refuse = nil
	if err := g.signIn(t, f); err != nil {
		t.Fatal(err)
	}
	// Later the owner takes the calendar back at Google. The next renewal says so.
	g.mu.Lock()
	g.given = slices.DeleteFunc(g.given, func(s string) bool { return s == calendar })
	g.token = "a2"
	g.mu.Unlock()
	if _, err := f.google(t, "GET", mailURL); err != nil {
		t.Fatal(err)
	}
	if c, _ = f.get(t, "google"); c.Status != Connected || !permission(c, "calendar").Missing || permission(c, "mail").Missing {
		t.Fatalf("%+v", c)
	}
	// Taking back everything asks for a sign-in, and a new one repairs it.
	g.mu.Lock()
	g.revoked, g.token = true, "a3"
	g.mu.Unlock()
	if _, err := f.google(t, "GET", mailURL); err == nil {
		t.Fatal("a revoked sign-in still works")
	}
	if c, _ = f.get(t, "google"); c.Status != NeedsSignIn || !permission(c, "mail").Missing {
		t.Fatalf("%+v", c)
	}
	g.mu.Lock()
	g.revoked = false
	g.mu.Unlock()
	if err := g.signIn(t, f); err != nil {
		t.Fatal(err)
	}
	if c, _ = f.get(t, "google"); c.Status != Connected || permission(c, "calendar").Missing {
		t.Fatalf("%+v", c)
	}
}

func TestConnectionFromBeforeTheChoiceKeepsEverything(t *testing.T) {
	f := newFixture(t)
	f.web.set((&googleAccount{token: "synthetic-access"}).serve)
	if err := f.store.add(Connection{ID: "google", Service: "google", Method: App, Name: "Google", Access: ReadOnly, Index: []string{"mail"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.credentials.ModifyRecord(t.Context(), record("google"), testGrant(accounts.Grant{Access: "synthetic-access", Refresh: "r"})); err != nil {
		t.Fatal(err)
	}
	c, _ := f.get(t, "google")
	for _, id := range []string{"mail", "calendar", "files"} {
		if p := permission(c, id); !p.Chosen || !p.Allowed || p.Changes || p.Missing {
			t.Fatalf("%+v", c)
		}
	}
	if _, err := f.google(t, "GET", calendarURL); err != nil {
		t.Fatal(err)
	}
}

func chatFixture(t *testing.T, f *fixture, request ChatRequest) *[]string {
	t.Helper()
	var mu sync.Mutex
	resumed := &[]string{}
	request.Service, request.Continuation = "google", "The synthetic request"
	f.options.Chat = &ChatOptions{
		Resolve: func(context.Context, string, string) (ChatRequest, error) { return request, nil },
		Resume: func(_ context.Context, _, _, text string) error {
			mu.Lock()
			defer mu.Unlock()
			*resumed = append(*resumed, text)
			return nil
		},
	}
	return resumed
}

func TestCardAddsAPermissionToAConnectedAccount(t *testing.T) {
	f, g := newGoogle(t, "mail")
	if err := g.signIn(t, f); err != nil {
		t.Fatal(err)
	}
	resumed := chatFixture(t, f, ChatRequest{Permissions: []string{"calendar", "made-up"}})
	flow, err := f.ReadChat(t.Context(), "chat", "card")
	if err != nil || flow.Status != "setup" || !permission(Connection{Permissions: flow.Permissions}, "mail").Allowed || !permission(Connection{Permissions: flow.Permissions}, "calendar").Missing || permission(Connection{Permissions: flow.Permissions}, "files").Chosen {
		t.Fatalf("%+v %v", flow, err)
	}
	if _, err := f.StartChat(t.Context(), "chat", "card", "made-up"); err == nil {
		t.Fatal("an unknown permission was accepted")
	}
	if flow, err = f.StartChat(t.Context(), "chat", "card", "calendar", "files"); err != nil || flow.Status != "signin" || len(*resumed) != 0 {
		t.Fatalf("%+v %v %v", flow, err, *resumed)
	}
	if _, err := f.google(t, "GET", mailURL); err != nil {
		t.Fatal("mail stopped while the owner was asked:", err)
	}
	g.refuse = []string{"https://www.googleapis.com/auth/drive.readonly"}
	if err := g.signIn(t, f); err != nil {
		t.Fatal(err)
	}
	until(t, "resume", func() bool {
		f.resumeChats()
		flow, err = f.ReadChat(t.Context(), "chat", "card")
		return err == nil && flow.Status == "completed"
	})
	if len(*resumed) != 1 || !strings.Contains((*resumed)[0], "did not let you use: Drive.") {
		t.Fatal(*resumed)
	}
	if view := (Connection{Permissions: flow.Permissions}); !permission(view, "calendar").Allowed || !permission(view, "files").Missing {
		t.Fatalf("%+v", flow)
	}
}

func TestCardAsksGoogleToAllowChangesOnce(t *testing.T) {
	f, g := newGoogle(t, "mail", "calendar")
	if err := g.signIn(t, f); err != nil {
		t.Fatal(err)
	}
	if _, err := f.google(t, "POST", mailURL); err == nil || !strings.Contains(err.Error(), `permissions ["mail"] and changes true`) {
		t.Fatal(err)
	}
	resumed := chatFixture(t, f, ChatRequest{Permissions: []string{"mail"}, Changes: true})
	if flow, err := f.StartChat(t.Context(), "chat", "card"); err != nil || flow.Status != "signin" {
		t.Fatalf("%+v %v", flow, err)
	}
	if err := g.signIn(t, f); err != nil {
		t.Fatal(err)
	}
	if !g.askedFor("gmail.modify") || !g.askedFor("gmail.readonly") || slices.Contains(g.asked, "https://www.googleapis.com/auth/calendar") {
		t.Fatal(g.asked)
	}
	until(t, "resume", func() bool { f.resumeChats(); return len(*resumed) > 0 })
	c, _ := f.get(t, "google")
	if c.Access != Ask || !permission(c, "mail").Changes || permission(c, "calendar").Changes || permission(c, "calendar").Missing {
		t.Fatalf("%+v", c)
	}
	// What cannot be undone still needs the owner's button.
	if _, err := f.google(t, "POST", "https://gmail.googleapis.com/gmail/v1/users/me/messages/send"); err == nil || !strings.Contains(err.Error(), "approval") {
		t.Fatal(err)
	}
}

func TestChatTableFromBeforeTheChoiceIsKept(t *testing.T) {
	f := newFixture(t)
	for _, column := range []string{"parts", "changes", "started"} {
		if err := f.store.exec("ALTER TABLE connector_chat DROP COLUMN " + column); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.store.exec("INSERT INTO connector_chat(session,call,delivery,service,continuation,status) VALUES('chat','card','d','google','x','setup')"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	chatFixture(t, f, ChatRequest{})
	if flow, err := f.StartChat(t.Context(), "chat", "card"); err != nil || flow.Step != "project" || !permission(Connection{Permissions: flow.Permissions}, "mail").Chosen {
		t.Fatalf("%+v %v", flow, err)
	}
}

func testGrant(g accounts.Grant) func(*credentials.Record) (*credentials.Record, error) {
	return func(*credentials.Record) (*credentials.Record, error) { return encodeGrant(g), nil }
}
