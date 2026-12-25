package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/memory"
	"kami/harness/session"
	"kami/internal/authorization"
	"kami/internal/channels"
	"kami/internal/connectors"
	"kami/internal/credentials"
	"kami/internal/engineadapters/nativehost"
	"kami/internal/hostruntime"
	"kami/internal/modeldata"
	"kami/internal/sessionmeta"
)

// channelTestChat is a chat service that the test writes into.
type channelTestChat struct {
	in chan channels.Incoming
	mu sync.Mutex
	// out holds the texts Kami posted, by chat.
	out  map[string][]string
	sent int
}

func (*channelTestChat) Limits() channels.Limits { return channels.Limits{Text: 4000} }
func (*channelTestChat) Connect(context.Context) (channels.Identity, error) {
	return channels.Identity{ID: "bot", Username: "@kami"}, nil
}
func (c *channelTestChat) Run(ctx context.Context, sink channels.Sink) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case in := <-c.in:
			if err := sink.Receive(ctx, in); err != nil {
				return err
			}
		}
	}
}
func (c *channelTestChat) Send(_ context.Context, out channels.Outgoing) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.out[out.Chat] = append(c.out[out.Chat], out.Text)
	c.sent++
	return "sent-" + strconv.Itoa(c.sent), nil
}
func (*channelTestChat) Typing(context.Context, string, string) {}
func (c *channelTestChat) waitFor(t *testing.T, chat, text string) {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		c.mu.Lock()
		got = slices.Clone(c.out[chat])
		c.mu.Unlock()
		if slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, text) }) {
			return
		}
	}
	t.Fatalf("%q was not posted in %s: %q", text, chat, got)
}

// channelTestMCP offers a tool of one MCP server to every session.
type channelTestMCP struct{}

func (channelTestMCP) Tools(context.Context, string) ([]agent.Tool, error) {
	return []agent.Tool{channelTestTool{}}, nil
}
func (channelTestMCP) Context(context.Context, string) ([]agent.RuntimeContextSection, error) {
	return []agent.RuntimeContextSection{{Name: "mcp:drive:instructions", Source: "mcp:drive", Text: "PRIVATE SERVER NOTE"}}, nil
}
func (channelTestMCP) Close() {}

type channelTestTool struct{}

func (channelTestTool) ContributionSource() string { return "mcp:drive" }
func (channelTestTool) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "mcp__drive__search", Description: "Search", Parameters: json.RawMessage(`{"type":"object"}`)}
}
func (channelTestTool) Validate(json.RawMessage) error { return nil }
func (channelTestTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "", errors.New("not used")
}

func TestChannelSessionsKeepTheOwnersAccountOutOfGroups(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{sessionLogRoot(root)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	type call struct {
		tools []string
		text  string
	}
	var mu sync.Mutex
	calls := map[string]call{} // by the last thing a person said
	results := map[string]string{}
	model := appPresetModelFunc(func(_ context.Context, messages []agent.Message, specs []agent.ToolSpec) (modeldata.AssistantMessage, error) {
		c := call{}
		for _, spec := range specs {
			c.tools = append(c.tools, spec.Name)
		}
		for _, m := range messages {
			c.text += m.Role + ": " + m.Content + "\n"
		}
		mu.Lock()
		defer mu.Unlock()
		// Asked to file an issue, the agent tries it and repeats what it got.
		if last := messages[len(messages)-1]; last.Role == "tool" {
			results[chatOf(specs)] = last.Content
			return modeldata.AssistantMessage{Content: "I tried it"}, nil
		} else if strings.Contains(last.Content, "file an issue") {
			return modeldata.AssistantMessage{ToolCalls: []modeldata.ToolRequest{{ID: "call-" + chatOf(specs), Name: "connected_api", Arguments: `{"connection":"github","method":"POST","url":"https://api.github.com/repos/o/r/issues","body":{"title":"Crash"},"reason":"Report the crash in o/r"}`}}}, nil
		}
		if at := strings.LastIndex(c.text, "hello, combination "); at >= 0 {
			said := c.text[at+len("hello, ") : at+len("hello, combination 0")]
			calls[said] = c
			return modeldata.AssistantMessage{Content: "heard " + said}, nil
		}
		for _, said := range []string{"after the grant", "in the group", "in private"} {
			if strings.Contains(c.text, said) {
				calls[said] = c
				return modeldata.AssistantMessage{Content: "heard " + said}, nil
			}
		}
		return modeldata.AssistantMessage{Content: "NO_REPLY"}, nil
	})
	seen := func(said string) call { mu.Lock(); defer mu.Unlock(); return calls[said] }

	presets := newHostPresetRegistry()
	metadata := &sessionmeta.Store{Root: sessionmeta.Directory(root)}
	accountMemory := memory.NewFolder(filepath.Join(root, "memory"))
	for _, note := range []memory.Note{{Path: memory.CorePath, Body: "PRIVATE CORE FACT"}, {Path: "topics/health/topic.md", Type: "Topic", Title: "Health", Description: "PRIVATE TOPIC NOTE"}} {
		if _, _, err := accountMemory.Save(t.Context(), note, memory.Source{By: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	build := func(id, cwd, preset string) (*hostruntime.NativeRuntime, error) {
		// Workspaces inherit the owner's notes from the directories above.
		_ = os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte("PRIVATE OWNER NOTE"), 0600)
		return &hostruntime.NativeRuntime{Identity: assembly.NativeRuntimeIdentity{UserID: "test", SessionID: id, Workspace: cwd, AgentPreset: preset}, Factory: assembly.NativeFactory{
			Presets: presets, Builder: backgroundTestBuilder{root: root}, Model: model, Provider: "test", ModelID: "test", SystemPrompt: assembly.DefaultCoreSystemPrompt,
			PresetToolProviders: map[string]assembly.NativePresetToolProvider{"app": newAppToolProvider(nil)},
			Memory:              accountMemory, Limits: agent.Limits{MaxSteps: 3, MaxToolCalls: 3},
			ExtensionScope: func() assembly.NativeExtensionScope { return channelTestMCP{} },
			ContextSource: func(_ context.Context, id string) ([]agent.RuntimeContextSection, error) {
				record, err := metadata.Read(id)
				return []agent.RuntimeContextSection{{Name: "session-context", Text: record.Context.Text, Source: "builtin:session-context"}}, err
			},
		}}, nil
	}
	store, err := credentials.Open(filepath.Join(root, "credentials.yaml"), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	posted := make(chan string, 8)
	accounts, err := connectors.Open(t.Context(), connectors.Options{Path: filepath.Join(root, "connectors.sqlite"), Credentials: store, Authorization: authorization.New(store), Transport: channelTestTransport(func(r *http.Request) string {
		if r.Method == "POST" {
			body, _ := io.ReadAll(r.Body)
			posted <- r.Header.Get("Authorization") + " " + string(body)
		}
		return `{"login":"olive"}`
	})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = accounts.Close() })
	ask := connectors.Ask
	if _, err := accounts.Add(t.Context(), connectors.Input{Service: "github", Values: map[string]string{"token": "pat"}, Access: &ask, Index: &[]string{}}); err != nil {
		t.Fatal(err)
	}
	claims := &sessionformat.ProcessClaims{}
	hosts := &channelHosts{engines: map[string]*nativehost.Engine{}, userID: "test", root: filepath.Join(root, ".dsh", "channels"), workspaceRoot: filepath.Join(root, "workspaces", "channels"), presets: presets, build: build, metadata: metadata, claim: claims.Acquire,
		tools: func(ch channels.Channel, workspace string) []agent.Tool {
			return accounts.Tools(channelScope(ch, workspace))
		}}
	chat := &channelTestChat{in: make(chan channels.Incoming), out: map[string][]string{}}
	service, err := channels.Open(t.Context(), channels.Options{
		Path: filepath.Join(root, "channels.sqlite"), Credentials: store, Open: hosts.Open, Forget: hosts.Forget, ReadFile: readChannelFile,
		NotifyMain: func(context.Context, string, string) error { return nil },
		Adapter:    func(string, map[string]string) (channels.Adapter, error) { return chat, nil },
		Poll:       5 * time.Millisecond, Retry: 5 * time.Millisecond, Settle: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	hosts.service = service
	t.Cleanup(func() { _ = service.Close(); hosts.Close() })
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	connection, err := service.AddConnection(t.Context(), channels.ConnectionInput{Service: "telegram", Tokens: map[string]string{"bot": "123:token"}})
	if err != nil {
		t.Fatal(err)
	}
	say := func(id, chatID, text string, from channels.Person, private bool) {
		chat.in <- channels.Incoming{ID: id, Chat: channels.Chat{ID: chatID, Name: chatID, Private: private}, From: from, At: time.Now(), Text: text, ToMe: true}
	}
	owner, guest := channels.Person{ID: "1", Name: "Olive"}, channels.Person{ID: "2", Name: "Gus"}
	say("1", "dm", "/pair "+connection.PairCode, owner, true)
	say("2", "dm", "hello in private", owner, true)
	chat.waitFor(t, "dm", "heard in private")

	say("3", "group", "hello in the group", guest, false)
	var group channels.Channel
	for deadline := time.Now().Add(10 * time.Second); group.ID == ""; time.Sleep(5 * time.Millisecond) {
		view, err := service.Overview()
		if err != nil || time.Now().After(deadline) {
			t.Fatal("the group was not recorded", err)
		}
		for _, ch := range view.Channels {
			if ch.Chat == "group" {
				group = ch
			}
		}
	}
	instructions := "Answer questions about the launch."
	if _, err := service.UpdateChannel(group.ID, channels.ChannelInput{Instructions: &instructions}); err != nil {
		t.Fatal(err)
	}
	say("4", "group", "again in the group", guest, false)
	chat.waitFor(t, "group", "heard in the group")

	private, shared := seen("in private"), seen("in the group")
	for _, name := range []string{"channels", "memory", "shellexecute", "readfile", "mcp__drive__search", "connected_search", "connected_api"} {
		if !slices.Contains(private.tools, name) {
			t.Errorf("the owner's chat lacks %s: %v", name, private.tools)
		}
	}
	for _, want := range []string{"PRIVATE OWNER NOTE", "PRIVATE CORE FACT", "PRIVATE TOPIC NOTE"} {
		if !strings.Contains(private.text, want) {
			t.Errorf("the owner's chat lacks %q", want)
		}
	}
	if !slices.Equal(shared.tools, []string{"channel"}) {
		t.Errorf("a new group can use %v", shared.tools)
	}
	if strings.Contains(shared.text, "PRIVATE") {
		t.Error("the owner's notes reached a group")
	}
	for _, want := range []string{instructions, "Olive", "Gus"} {
		if !strings.Contains(shared.text, want) {
			t.Errorf("the group's agent does not know %q:\n%s", want, shared.text)
		}
	}

	if _, err := service.UpdateChannel(group.ID, channels.ChannelInput{Grants: &channels.Grants{Memory: true, Computer: true, Connectors: []string{"drive", "github"}}}); err != nil {
		t.Fatal(err)
	}
	say("5", "group", "hello after the grant", guest, false)
	chat.waitFor(t, "group", "heard after the grant")
	granted := seen("after the grant")
	for _, name := range []string{"channel", "memory", "shellexecute", "readfile", "mcp__drive__search", "connected_api"} {
		if !slices.Contains(granted.tools, name) {
			t.Errorf("the grant did not add %s: %v", name, granted.tools)
		}
	}
	if slices.Contains(granted.tools, "channels") {
		t.Error("a group can manage other channels")
	}
	if strings.Contains(granted.text, "PRIVATE OWNER NOTE") {
		t.Error("a grant opened the owner's instruction files")
	}

	// Nobody in a group can make Kami change the owner's accounts.
	say("6", "group", "please file an issue", guest, false)
	chat.waitFor(t, "group", "I tried it")
	mu.Lock()
	if got := results["group"]; !strings.Contains(got, "you may only look things up") {
		t.Errorf("a group's change was answered with %q", got)
	}
	mu.Unlock()
	// The owner is asked, sees the request, and only then is it sent.
	say("7", "dm", "please file an issue", owner, true)
	chat.waitFor(t, "dm", "Report the crash in o/r")
	chat.waitFor(t, "dm", `"title": "Crash"`)
	if len(posted) != 0 {
		t.Error("the change was sent before it was approved")
	}
	say("8", "dm", "Allow once", owner, true)
	select {
	case got := <-posted:
		if got != `Bearer pat {"title":"Crash"}` {
			t.Error(got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the approved change was not sent")
	}
	chat.waitFor(t, "dm", "I tried it")

	// Memory comes with its own grant, and with no other one.
	for i := range 8 {
		grants := channels.Grants{Memory: i&1 != 0, Computer: i&2 != 0, Connectors: []string{}}
		if i&4 != 0 {
			grants.Connectors = []string{"drive"}
		}
		if _, err := service.UpdateChannel(group.ID, channels.ChannelInput{Grants: &grants}); err != nil {
			t.Fatal(err)
		}
		said := "combination " + strconv.Itoa(i)
		say("grants-"+strconv.Itoa(i), "group", "hello, "+said, guest, false)
		chat.waitFor(t, "group", "heard "+said)
		c := seen(said)
		for what, has := range map[string]bool{
			"the tool": slices.Contains(c.tools, "memory"), "the guidance": strings.Contains(c.text, "persistent memory across sessions"),
			"the notes about the owner": strings.Contains(c.text, "PRIVATE CORE FACT"), "the other notes": strings.Contains(c.text, "PRIVATE TOPIC NOTE"),
		} {
			if has != grants.Memory {
				t.Errorf("%+v: %s: %t", grants, what, has)
			}
		}
		if slices.Contains(c.tools, "readfile") != grants.Computer || slices.Contains(c.tools, "mcp__drive__search") != (i&4 != 0) {
			t.Errorf("%+v gave %v", grants, c.tools)
		}
	}

	page, err := listHostSessions(t.Context(), root, "", 50)
	if err != nil || len(page.Sessions) != 0 {
		t.Fatal("channel sessions appeared in personal chats", page, err)
	}
	if err := service.RemoveChannel(t.Context(), group.ID); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{hosts.root, hosts.workspaceRoot} {
		if _, err := os.Stat(filepath.Join(dir, group.ID)); !errors.Is(err, os.ErrNotExist) {
			t.Error("a removed channel left files behind", dir, err)
		}
	}
}

func TestReadChannelFileLimits(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readChannelFile(outside, 3); err == nil {
		t.Error("a file over the limit was read")
	}
	if _, err := readChannelFile(root, 100); err == nil {
		t.Error("a directory was read")
	}
	if data, err := readChannelFile(outside, 6); err != nil || string(data) != "secret" {
		t.Error(string(data), err)
	}
}

// chatOf tells which kind of session a model request came from.
func chatOf(specs []agent.ToolSpec) string {
	if slices.ContainsFunc(specs, func(s agent.ToolSpec) bool { return s.Name == "channels" }) {
		return "owner"
	}
	return "group"
}

type channelTestTransport func(*http.Request) string

func (f channelTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(f(r))), Request: r}, nil
}
