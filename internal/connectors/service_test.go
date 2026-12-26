package connectors

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/internal/approvals"
	"kami/internal/authorization"
	"kami/internal/credentials"
	"kami/internal/mcpclient"
	mcpconfig "kami/mcp"
	"kami/thirdparty/accounts"
)

// web answers for every service. Tests replace pages while connections run.
type web struct {
	mu    sync.Mutex
	serve http.HandlerFunc
	calls []string
}

func (f *web) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Host+r.URL.Path)
	w := httptest.NewRecorder()
	f.serve(w, r)
	res := w.Result()
	res.Request = r
	return res, nil
}

func (f *web) set(serve http.HandlerFunc) { f.mu.Lock(); f.serve = serve; f.mu.Unlock() }

type fakeMCP struct {
	mu      sync.Mutex
	servers map[string]mcpconfig.Server
	fail    int
	signOut []string
}

func (f *fakeMCP) Register(_ context.Context, name, _ string, config mcpconfig.Server) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail > 0 {
		f.fail--
		return errors.New("no network")
	}
	f.servers[name] = config
	return config.Validate()
}
func (f *fakeMCP) Release(_ context.Context, name, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.servers, name)
	return nil
}
func (f *fakeMCP) ListViews() []mcpconfig.ManagedServerView {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []mcpconfig.ManagedServerView{}
	for name := range f.servers {
		out = append(out, mcpconfig.ManagedServerView{Name: name, Status: mcpconfig.ManagedServerStatus{State: "waiting-authorization"}})
	}
	return out
}
func (f *fakeMCP) DisconnectAuthorization(_ context.Context, name string) (mcpconfig.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signOut = append(f.signOut, name)
	return mcpconfig.Status{}, nil
}

type fixture struct {
	*Service
	web           *web
	mcp           *fakeMCP
	credentials   *credentials.Store
	authorization *authorization.Service
	dir           string
	// These stay empty unless a test wants changes to be held.
	approvals *approvals.Service
	callTool  func(ctx context.Context, server, tool string, args json.RawMessage) (string, error)
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{web: &web{serve: http.NotFound}, mcp: &fakeMCP{servers: map[string]mcpconfig.Server{}}, dir: t.TempDir()}
	var err error
	if f.credentials, err = credentials.Open(filepath.Join(f.dir, "credentials.yaml"), credentials.Options{}); err != nil {
		t.Fatal(err)
	}
	f.authorization = authorization.New(f.credentials)
	f.open(t)
	t.Cleanup(func() { _ = f.Close(); _ = f.credentials.Close() })
	return f
}

func (f *fixture) open(t *testing.T) {
	t.Helper()
	s, err := Open(context.Background(), Options{Path: filepath.Join(f.dir, "connectors.sqlite"), Credentials: f.credentials, Authorization: f.authorization, MCP: f.mcp, Transport: f.web, Every: time.Hour, Items: 50, Approvals: f.approvals, CallTool: f.callTool})
	if err != nil {
		t.Fatal(err)
	}
	f.Service = s
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out:", what)
		}
	}
}

// synced asks for a sync and waits until it has run.
func (f *fixture) synced(t *testing.T, id string) Connection {
	t.Helper()
	until(t, "first sync", func() bool { c, _ := f.get(t, id); return !c.Syncing })
	f.web.mu.Lock()
	before := len(f.web.calls)
	f.web.mu.Unlock()
	if err := f.Sync(id); err != nil {
		t.Fatal(err)
	}
	until(t, "sync of "+id, func() bool {
		f.web.mu.Lock()
		moved := len(f.web.calls) > before
		f.web.mu.Unlock()
		c, _ := f.get(t, id)
		return moved && !c.Syncing
	})
	c, _ := f.get(t, id)
	return c
}

func (f *fixture) get(t *testing.T, id string) (Connection, bool) {
	t.Helper()
	list, err := f.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.ID == id {
			return c, true
		}
	}
	return Connection{}, false
}

func (f *fixture) find(t *testing.T, scope Scope, args string) string {
	t.Helper()
	for _, tool := range f.Tools(scope) {
		if tool.Spec().Name == "connected_search" {
			out, err := tool.Execute(t.Context(), json.RawMessage(args))
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
	}
	t.Fatal("no search tool")
	return ""
}

// todo serves a Todoist account with the given tasks.
func todo(tasks *[]map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/v1/user":
			_, _ = io.WriteString(w, `{"email":"me@example.com"}`)
		case "/api/v1/projects":
			_, _ = io.WriteString(w, `{"results":[]}`)
		case "/api/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": *tasks})
		default:
			http.NotFound(w, r)
		}
	}
}

func TestTokenConnectionIsCheckedIndexedAndRemoved(t *testing.T) {
	f := newFixture(t)
	tasks := []map[string]any{{"id": "1", "content": "Renew passport", "description": "Bring two photos"}, {"id": "2", "content": "买牛奶和面包"}}
	f.web.set(todo(&tasks))
	if _, err := f.Add(t.Context(), Input{Service: "todoist", Values: map[string]string{"token": "bad"}}); !errors.Is(err, ErrInvalid) {
		t.Fatal("a refused token was accepted", err)
	}
	if list, _ := f.List(); len(list) != 0 {
		t.Fatal("a failed connection was saved")
	}
	shell := true
	c, err := f.Add(t.Context(), Input{Service: "todoist", Values: map[string]string{"token": " good "}, Shell: &shell})
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != "todoist" || c.Account != "me@example.com" || c.Status != Connected || c.Access != ReadOnly {
		t.Fatalf("%+v", c)
	}
	if raw, _ := json.Marshal(c); strings.Contains(string(raw), "good") {
		t.Error("the API returned the token")
	}
	if !slices.Contains(f.Environment(), "TODOIST_API_TOKEN=good") {
		t.Error("the shared token did not reach the environment")
	}
	until(t, "index", func() bool { c, _ = f.get(t, "todoist"); return len(c.Indexed) == 1 })
	if c.Indexed[0].Items != 2 || c.Indexed[0].At.IsZero() {
		t.Fatalf("%+v", c.Indexed)
	}
	all := Scope{All: true}
	for query, want := range map[string]string{"photo": "Renew passport", `"two photos"`: "Renew passport", "passport unrelated": "Renew passport", "牛奶": "买牛奶", "": "Renew passport"} {
		args, _ := json.Marshal(map[string]string{"query": query})
		if out := f.find(t, all, string(args)); !strings.Contains(out, want) {
			t.Errorf("%q found %s", query, out)
		}
	}
	if out := f.find(t, all, `{"query":"\" OR * NEAR("}`); !strings.Contains(out, "[") {
		t.Error(out)
	}

	// One task changes, one disappears.
	f.web.mu.Lock()
	tasks = []map[string]any{{"id": "1", "content": "Renew passport", "description": "Bring one form"}}
	f.web.mu.Unlock()
	c = f.synced(t, "todoist")
	if c.Indexed[0].Items != 1 {
		t.Errorf("a deleted task stayed: %+v", c.Indexed)
	}
	if out := f.find(t, all, `{"query":"photos"}`); strings.Contains(out, "passport") {
		t.Error("old text is still found")
	}
	if out := f.find(t, all, `{"query":"form"}`); !strings.Contains(out, "passport") {
		t.Error("new text is not found")
	}

	// A channel that was not granted this connection has no tools at all.
	if tools := f.Tools(Scope{Connections: []string{"github"}, ReadOnly: true}); len(tools) != 0 {
		t.Error("another connection's tools appeared")
	}

	// A sign-in that stops working keeps the index and shows why.
	f.web.set(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) })
	if c = f.synced(t, "todoist"); c.Status != Failed || c.Error == "" || c.Indexed[0].Items != 1 {
		t.Errorf("%+v", c)
	}

	second, err := f.Add(t.Context(), Input{Service: "todoist", Values: map[string]string{"token": "good"}})
	if err == nil {
		t.Error("a refused token was accepted", second)
	}
	if err := f.Remove(t.Context(), "todoist"); err != nil {
		t.Fatal(err)
	}
	if info, _ := f.credentials.Describe(reference("todoist", "token")); info.Configured {
		t.Error("the token was kept")
	}
	var left int
	if err := f.store.db.QueryRow("SELECT count(*) FROM docs").Scan(&left); err != nil || left != 0 {
		t.Error("indexed text was kept", left, err)
	}
	if err := f.Remove(t.Context(), "todoist"); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}

// A sync outlasts a limit and a short outage. Starting again would cost the pages
// that it has read, and the next regular sync is far away.
func TestASyncOutlastsLimitsAndShortOutages(t *testing.T) {
	for name, down := range map[string]func(sent int, since time.Duration) int{
		"two requests per window": func(sent int, _ time.Duration) int {
			if sent > 2 {
				return 429
			}
			return 200
		},
		"six seconds of outage": func(_ int, since time.Duration) int {
			if since < 6*time.Second {
				return 503
			}
			return 200
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			pages := []string{`"next_cursor":"b"`, `"next_cursor":"c"`, `"next_cursor":null`}
			var first, window time.Time
			sent := 0
			f.web.set(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/user" {
					_, _ = io.WriteString(w, `{"email":"ada@example.com"}`)
					return
				}
				now := time.Now()
				if first.IsZero() {
					first = now
				}
				if now.Sub(window) > 4*time.Second {
					window, sent = now, 0
				}
				sent++
				if status := down(sent, now.Sub(first)); status != 200 {
					w.WriteHeader(status)
					return
				}
				page := strings.Index("abc", cmp.Or(r.URL.Query().Get("cursor"), "a"))
				if strings.HasSuffix(r.URL.Path, "/tasks") {
					fmt.Fprintf(w, `{"results":[{"id":"%d","content":"Task %d"}],%s}`, page, page, pages[page])
				} else {
					_, _ = io.WriteString(w, `{"results":[]}`)
				}
			})
			c, err := f.Add(t.Context(), Input{Service: "todoist", Values: map[string]string{"token": "good"}})
			if err != nil {
				t.Fatal(err)
			}
			until(t, "all three pages", func() bool {
				c, _ := f.get(t, c.ID)
				return len(c.Indexed) > 0 && c.Indexed[0].Items == 3
			})
		})
	}
}

func TestIndexKeepsWhatAnIncompleteListingDidNotReach(t *testing.T) {
	f := newFixture(t)
	page := func(items string, next string) string {
		return `{"messages":[` + items + `],"nextPageToken":"` + next + `"}`
	}
	fail := false
	fetched := map[string]int{}
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		id, message := strings.CutPrefix(r.URL.Path, "/gmail/v1/users/me/messages/")
		switch {
		case message:
			fetched[id]++
			_, _ = io.WriteString(w, `{"payload":{"headers":[{"name":"Subject","value":"Mail `+id+`"}]}}`)
		case r.URL.Query().Get("pageToken") == "2" && fail:
			w.WriteHeader(400)
		case r.URL.Query().Get("pageToken") == "2":
			_, _ = io.WriteString(w, page(`{"id":"b"}`, ""))
		default:
			_, _ = io.WriteString(w, page(`{"id":"a"}`, "2"))
		}
	})
	service, _ := accounts.Find("google")
	client := &accounts.Client{Service: service, Transport: f.web, Token: func(context.Context, string) (string, error) { return "t", nil }}
	count := func() int {
		n := 0
		_ = f.store.db.QueryRow("SELECT count(*) FROM docs").Scan(&n)
		return n
	}
	for run, want := range []error{nil, errors.New("x"), nil} {
		fail = want != nil
		err := f.syncSource(t.Context(), client, "g", service.Sources[0], int64(run+1))
		if (err != nil) != (want != nil) {
			t.Fatal(run, err)
		}
		text := ""
		if err != nil {
			text = err.Error()
		}
		if err := f.store.finish("g", "mail", int64(run+1), text); err != nil {
			t.Fatal(err)
		}
		if count() != 2 {
			t.Fatalf("run %d left %d items", run, count())
		}
	}
	if fetched["a"] != 1 || fetched["b"] != 1 {
		t.Error("unchanged mail was fetched again", fetched)
	}
}

func TestAppSignInRenewsAndReportsRevocation(t *testing.T) {
	f := newFixture(t)
	refresh, revoked := "r1", false
	valid := "a1"
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "oauth2.googleapis.com" {
			_ = r.ParseForm()
			if r.Form.Get("client_secret") != "shh" || revoked || r.Form.Get("grant_type") == "refresh_token" && r.Form.Get("refresh_token") != refresh || r.Form.Get("grant_type") == "authorization_code" && (r.Form.Get("code") != "the-code" || r.Form.Get("code_verifier") == "") {
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": valid, "refresh_token": refresh, "expires_in": 3600})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+valid {
			w.WriteHeader(401)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/userinfo") {
			_, _ = io.WriteString(w, `{"email":"me@example.com"}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	})
	c, err := f.Add(t.Context(), Input{Service: "google", Values: map[string]string{"clientId": "app", "clientSecret": "shh"}})
	if err != nil || c.Status != NeedsSignIn || c.Method != App {
		t.Fatalf("%+v %v", c, err)
	}
	signIn := func(change func(url.Values)) (authorization.Outcome, string, error) {
		scope := ""
		out, err := f.authorization.Begin(t.Context(), record("google"), "browser", authorization.Interaction{Prompt: func(_ context.Context, p authorization.Prompt) (string, error) {
			u, err := url.Parse(p.Loopback.AuthorizationURL)
			if err != nil {
				return "", err
			}
			scope = u.Query().Get("scope")
			answer := url.Values{"code": {"the-code"}, "state": {u.Query().Get("state")}}
			if change != nil {
				change(answer)
			}
			return u.Query().Get("redirect_uri") + "?" + answer.Encode(), nil
		}})
		return out, scope, err
	}
	if _, _, err := signIn(func(v url.Values) { v.Set("state", "forged") }); err == nil {
		t.Fatal("a forged answer was accepted")
	}
	out, scope, err := signIn(nil)
	if err != nil || out.Status != "authorized" || strings.Contains(scope, "modify") || !strings.Contains(scope, "gmail.readonly") {
		t.Fatal(out, scope, err)
	}
	if c, _ = f.get(t, "google"); c.Status != Connected || c.Account != "me@example.com" {
		t.Fatalf("%+v", c)
	}

	// The service drops the access token and hands out a new refresh token.
	f.web.mu.Lock()
	valid = "a2"
	f.web.mu.Unlock()
	client, err := f.client(c)
	if err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	for range 5 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if out, err := client.Do(context.Background(), accounts.Request{Method: "GET", URL: "https://gmail.googleapis.com/x"}); err != nil || out.Status != 200 {
				t.Error(out.Status, err)
			}
		}()
	}
	wait.Wait()

	// Only the user's choice and a new sign-in let Kami make changes.
	read, ask := ReadOnly, Ask
	// Reading goes on while the wider permission is missing.
	if c, err = f.Update(t.Context(), "google", Input{Access: &ask}); err != nil || c.Status != Connected || !permission(c, "mail").Missing {
		t.Fatalf("%+v %v", c, err)
	}
	if _, scope, err := signIn(nil); err != nil || !strings.Contains(scope, "gmail.modify") {
		t.Fatal(scope, err)
	}
	if c, err = f.Update(t.Context(), "google", Input{Access: &read}); err != nil || c.Status != Connected {
		t.Fatalf("%+v %v", c, err)
	}
	if _, scope, err := signIn(nil); err != nil || strings.Contains(scope, "modify") {
		t.Fatal(scope, err)
	}
	// Reading goes on while the wider permission is missing.
	if c, err = f.Update(t.Context(), "google", Input{Access: &ask}); err != nil || c.Status != Connected || !permission(c, "mail").Missing {
		t.Fatalf("%+v %v", c, err)
	}

	f.web.mu.Lock()
	revoked, valid = true, "a3"
	f.web.mu.Unlock()
	var rejected *accounts.Rejected
	if _, err := client.Do(t.Context(), accounts.Request{Method: "GET", URL: "https://gmail.googleapis.com/x"}); !errors.As(err, &rejected) {
		t.Fatal(err)
	}
	if c, _ = f.get(t, "google"); c.Status != NeedsSignIn {
		t.Fatalf("%+v", c)
	}
	// The connection and its sign-in come back after a restart.
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	if entries := f.authorization.List(); len(entries) != 1 || entries[0].Key != "connector/google" {
		t.Fatal(entries)
	}
	if err := f.Remove(t.Context(), "google"); err != nil || len(f.authorization.List()) != 0 {
		t.Fatal("the sign-in outlived its connection", err)
	}
	data, _ := os.ReadFile(filepath.Join(f.dir, "credentials.yaml"))
	if strings.Contains(string(data), "shh") || strings.Contains(string(data), "r1") {
		t.Error("secrets were kept")
	}
}

func TestCustomServerAsksForSignInOnlyWhenItNeedsOne(t *testing.T) {
	f := newFixture(t)
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "private.example.com" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	for _, name := range []string{"public", "private"} {
		if _, err := f.Add(t.Context(), Input{Service: custom, Name: &name, URL: "https://" + name + ".example.com/mcp"}); err != nil {
			t.Fatal(err)
		}
		until(t, "registration of "+name, func() bool {
			f.mcp.mu.Lock()
			defer f.mcp.mu.Unlock()
			server, found := f.mcp.servers[name]
			if found && (server.OAuth != nil) != (name == "private") {
				t.Fatalf("%s was registered with OAuth %v", name, server.OAuth)
			}
			return found
		})
	}
}

func TestToolServerConnections(t *testing.T) {
	f := newFixture(t)
	c, err := f.Add(t.Context(), Input{Service: "linear", Method: SignIn})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "registration", func() bool { c, _ = f.get(t, "linear"); return c.Status == NeedsSignIn })
	if f.mcp.servers["linear"].OAuth == nil || f.mcp.servers["linear"].URL != "https://mcp.linear.app/mcp" {
		t.Error("the server was registered without a sign-in")
	}
	name := "My Tracker!"
	c, err = f.Add(t.Context(), Input{Service: custom, Name: &name, URL: "https://tools.example.com/mcp", Values: map[string]string{"token": "tok"}})
	if err != nil || c.ID != "my-tracker" {
		t.Fatalf("%+v %v", c, err)
	}
	until(t, "custom registration", func() bool {
		f.mcp.mu.Lock()
		defer f.mcp.mu.Unlock()
		return f.mcp.servers["my-tracker"].Headers["Authorization"] == "Bearer ${credential:KAMI_CONNECTOR_MY_TRACKER_TOKEN}"
	})
	for _, bad := range []Input{{Service: custom, URL: "https://x.example.com"}, {Service: custom, Name: &name, URL: "ftp://x"}, {Service: "nothing"}, {Service: "github"}, {Service: "gitlab", Values: map[string]string{"site": "a b", "token": "x"}}, {Service: "github", Values: map[string]string{"other": "x"}}} {
		if _, err := f.Add(t.Context(), bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if err := f.Remove(t.Context(), "linear"); err != nil {
		t.Fatal(err)
	}
	f.mcp.mu.Lock()
	defer f.mcp.mu.Unlock()
	if _, kept := f.mcp.servers["linear"]; kept || !slices.Contains(f.mcp.signOut, "linear") {
		t.Error("the server stayed connected")
	}
}

func TestAPIToolLimits(t *testing.T) {
	f := newFixture(t)
	tasks := []map[string]any{}
	f.web.set(todo(&tasks))
	write := Write
	if _, err := f.Add(t.Context(), Input{Service: "todoist", Values: map[string]string{"token": "good"}, Access: &write}); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	call := func(scope Scope, args string) (string, error) {
		for _, tool := range f.Tools(scope) {
			if tool.Spec().Name == "connected_api" {
				return tool.Execute(t.Context(), json.RawMessage(args))
			}
		}
		return "", errors.New("no tool")
	}
	own, shared := Scope{All: true, Workspace: workspace}, Scope{Connections: []string{"todoist"}, ReadOnly: true}
	out, err := call(own, `{"connection":"todoist","method":"GET","url":"https://api.todoist.com/api/v1/user"}`)
	if err != nil || !strings.Contains(out, "HTTP 200") || !strings.Contains(out, "me@example.com") {
		t.Fatal(out, err)
	}
	if _, err := call(own, `{"connection":"todoist","method":"GET","url":"https://api.todoist.com/api/v1/user","save_as":"out/me.json"}`); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(workspace, "out", "me.json")); !strings.Contains(string(data), "me@example.com") {
		t.Error("the answer was not saved")
	}
	secret := filepath.Join(t.TempDir(), "secret")
	_ = os.WriteFile(secret, []byte("x"), 0o600)
	_ = os.Symlink(secret, filepath.Join(workspace, "link"))
	for scope, args := range map[*Scope][]string{
		&own: {
			`{"connection":"todoist","method":"GET","url":"https://evil.example.com/"}`,
			`{"connection":"github","method":"GET","url":"https://api.github.com/user"}`,
			`{"connection":"todoist","method":"GET","url":"https://api.todoist.com/","headers":{"Authorization":"x"}}`,
			`{"connection":"todoist","method":"GET","url":"https://api.todoist.com/","headers":{"X-HTTP-Method-Override":"DELETE"}}`,
			`{"connection":"todoist","method":"GET","url":"https://api.todoist.com/api/v1/user","save_as":"../x"}`,
			`{"connection":"todoist","method":"POST","url":"https://api.todoist.com/api/v1/tasks","body_file":"link"}`,
		},
		&shared: {
			`{"connection":"todoist","method":"POST","url":"https://api.todoist.com/api/v1/tasks","body":{"content":"x"}}`,
			`{"connection":"todoist","method":"GET","url":"https://api.todoist.com/api/v1/user","save_as":"x"}`,
		},
	} {
		for _, a := range args {
			if out, err := call(*scope, a); err == nil {
				t.Errorf("%s: %s", a, out)
			}
		}
	}
	f.web.mu.Lock()
	defer f.web.mu.Unlock()
	if slices.ContainsFunc(f.web.calls, func(c string) bool { return strings.HasPrefix(c, "POST") }) {
		t.Error("a refused change was sent", f.web.calls)
	}
}

func TestServiceToolsNeedPermission(t *testing.T) {
	f := newFixture(t)
	c, err := f.Add(t.Context(), Input{Service: "notion", Method: SignIn})
	if err != nil || c.Access != ReadOnly {
		t.Fatalf("%+v %v", c, err)
	}
	own := Scope{All: true}
	try := func(scope Scope, server string, readOnly bool) error {
		return f.Guard(scope)(t.Context(), server, mcpclient.ToolDefinition{RawName: "create_page", ReadOnly: readOnly}, json.RawMessage(`{}`))
	}
	for name, err := range map[string]error{"look up": try(own, c.ID, true), "another server": try(own, "by-hand", false)} {
		if err != nil {
			t.Error(name, err)
		}
	}
	if err := try(own, c.ID, false); err == nil {
		t.Error("a new connection made a change")
	}
	ask, write := Ask, Write
	if _, err := f.Update(t.Context(), c.ID, Input{Access: &ask}); err != nil {
		t.Fatal(err)
	}
	// Nobody pressed a button in any of these.
	for _, scope := range []Scope{own, {All: true, Unattended: true}, {ReadOnly: true}} {
		if err := try(scope, c.ID, false); err == nil {
			t.Errorf("%+v made a change without an answer", scope)
		}
	}
	if _, err := f.Update(t.Context(), c.ID, Input{Access: &write}); err != nil {
		t.Fatal(err)
	}
	if err := try(own, c.ID, false); err != nil {
		t.Error(err)
	}
	if err := try(Scope{ReadOnly: true}, c.ID, false); err == nil {
		t.Error("other people made a change")
	}
}

func TestHTTP(t *testing.T) {
	f := newFixture(t)
	tasks := []map[string]any{}
	f.web.set(todo(&tasks))
	call := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		f.Handler().ServeHTTP(w, httptest.NewRequest(method, Path+path, strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	if code, out := call("GET", "", ""); code != 200 || !strings.Contains(out, `"methods":["app"]`) || !strings.Contains(out, accounts.Redirect) {
		t.Fatal(code, out)
	}
	if code, out := call("POST", "", `{"service":"todoist","values":{"token":"bad"}}`); code != 400 || !strings.Contains(out, "sign-in") {
		t.Error(code, out)
	}
	if code, out := call("POST", "", `{"service":"todoist","values":{"token":"good"}}`); code != 201 || strings.Contains(out, "good") {
		t.Error(code, out)
	}
	if code, out := call("PATCH", "/todoist", `{"index":[],"access":"read","name":"Mine"}`); code != 200 || !strings.Contains(out, `"index":[]`) || !strings.Contains(out, "Mine") {
		t.Error(code, out)
	}
	for _, bad := range [][3]string{{"PATCH", "/todoist", `{"access":"all"}`}, {"PATCH", "/todoist", `{"index":["mail"]}`}, {"PATCH", "/todoist", `{"unknown":1}`}} {
		if code, out := call(bad[0], bad[1], bad[2]); code != 400 {
			t.Error(bad, code, out)
		}
	}
	if code, _ := call("POST", "/todoist/sync", ""); code != 202 {
		t.Error(code)
	}
	if code, _ := call("DELETE", "/todoist", ""); code != 204 {
		t.Error(code)
	}
	if code, _ := call("DELETE", "/todoist", ""); code != 404 {
		t.Error(code)
	}
}

func TestApprovalShowsMailAsText(t *testing.T) {
	out := readableBody([]byte(`{"raw":"VG86IGJvQGV4YW1wbGUuY29tCgpIaSBCbyE","x":[1]}`))
	if !strings.Contains(out, "To: bo@example.com\n\nHi Bo!") || strings.Contains(out, "VG86") {
		t.Error(out)
	}
	if out := fence("a ``` b"); !strings.HasPrefix(out, "````\n") {
		t.Error(out)
	}
}

func TestApprovalShowsTheWholeRequest(t *testing.T) {
	in := accounts.Request{Method: "POST", URL: "https://api.example.com/x", Header: http.Header{"X-Target": {"everyone"}}, Body: []byte(strings.Repeat("a", 13000))}
	out := requestDetail(apiArgs{}, in)
	if !strings.Contains(out, "X-Target: everyone") || !strings.Contains(out, "[Not shown: the last 1000 of 13000 bytes]") {
		t.Error(out[:200], out[len(out)-200:])
	}
	in.Body = []byte("short")
	if out = requestDetail(apiArgs{}, in); !strings.HasSuffix(out, "short") {
		t.Error(out)
	}
	out = requestDetail(apiArgs{BodyFile: "note.txt"}, in)
	if !strings.Contains(out, "note.txt (5 bytes, SHA-256 f9b0078b5df596d2ea19010c001bbd009e651de2c57e8fb7e355f31eb9d3f739)") || !strings.HasSuffix(out, "short") {
		t.Error(out)
	}
}
