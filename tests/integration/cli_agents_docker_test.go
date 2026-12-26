package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/internal/cliagents"
	"kami/internal/config"
	"kami/internal/testsupport/clifixture"
	dockerapi "kami/thirdparty/docker"
)

// A new Host gets all four CLIs and their accounts, updates them, and loses its container
// while Codex works on a task. The next container has the same CLIs and accounts, and the
// task goes on where it was. The vendors are stand-ins, so nobody's account is needed and
// no CLI is downloaded from the internet.
func TestDockerCLIAgentsSurviveUpdatesAndAReplacedContainer(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("set RUN_DOCKER_INTEGRATION=1; requires the built Host image")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Minute)
	defer cancel()

	// The chat's model has nothing to do but to hear of the task's result.
	heard := make(chan struct{}, 1)
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	model := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fixtureTitleResponse(w, r) {
			return
		}
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), cliReport) {
			select {
			case heard <- struct{}{}:
			default:
			}
		}
		payload, _ := json.Marshal(map[string]any{"type": "response.completed", "response": map[string]any{"id": uuid.NewString(), "status": "completed", "output": []any{
			map[string]any{"type": "message", "id": "done", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "Done"}}}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: response.completed\ndata: %s\n\n", payload)
	}))
	model.Listener = listener
	model.Start()
	defer model.Close()

	c := dockerFixtureConfig()
	raw, err := dockerapi.Client{}.Run(ctx, nil, "image", "inspect", "--format", "{{.Architecture}}", c.Runtime.Image)
	if err != nil {
		t.Fatal(err)
	}
	vendors := newCLIVendors(t, "linux", strings.TrimSpace(string(raw)))
	c.Runtime.Image = vendors.image(t, ctx, c.Runtime.Image)
	c.Model.Main = config.MainModel{Provider: "custom", Name: "agents-fixture", Protocol: "responses", BaseURL: fmt.Sprintf("http://host.docker.internal:%d", listener.Addr().(*net.TCPAddr).Port), Auth: "bearer", APIKey: "fixture-model-key", ContextWindow: config.ModelContextWindow}
	c.Web.Provider, c.Web.APIKey = "deepseek", "fixture-search-key"
	vendors.publish(t, "1.0.0")

	manager := newFixtureManager(t, c)
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := manager.Delete(cleanup); err != nil {
			t.Error(err)
		}
	}()
	if err := manager.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(manager.Handler())
	defer server.Close()
	host := cliHost{T: t, ctx: ctx, url: server.URL}

	// OpenCode is not in this check: the Host installs it by itself for the API key in the
	// model settings.
	for _, cli := range host.agents().CLIs {
		if cli.ID != cliagents.OpenCode && cli.Version != "" {
			t.Fatalf("a new Host already has %s %s", cli.ID, cli.Version)
		}
	}
	host.signInEverywhere()
	host.haveVersion("1.0.0", "")

	vendors.publish(t, "1.1.0")
	for _, spec := range cliagents.Specs() {
		host.call("POST", "/v1/agents/clis/"+string(spec.ID)+"/update", "", nil, http.StatusOK, http.StatusAccepted)
	}
	host.haveVersion("1.1.0", "1.0.0")

	var session struct{ SessionID string }
	host.call("POST", "/v1/sessions", "", &session, http.StatusCreated)
	accounts := host.accounts()
	var started struct{ Task struct{ ID string } }
	host.call("POST", "/v1/agents/tasks", fmt.Sprintf(`{"sessionId":%q,"description":"Write the report","prompt":"Write the report.","cli":"codex","account":%q}`, session.SessionID, accounts[cliagents.Codex]), &started, http.StatusCreated)
	host.taskIs(started.Task.ID, "at work", func(task cliTask) bool { return task.State == "running" && task.Step != "" })

	downloads, before := vendors.registry.Downloads(), manager.Instance(ctx)
	host.call("DELETE", "/v1/host/instance", "", nil, http.StatusNoContent)
	host.call("POST", "/v1/host/start", "", nil, http.StatusOK)
	after := manager.Instance(ctx)
	if before == nil || after == nil || before.Ref == after.Ref {
		t.Fatal("the container was not replaced", before, after)
	}

	// Codex's second recording takes nothing but the same conversation and one message.
	done := host.taskIs(started.Task.ID, "completed", func(task cliTask) bool { return task.State == "completed" })
	if text := done.text(); !strings.Contains(text, cliReport) || !strings.Contains(text, "Kami restarted.") {
		t.Errorf("the task did not go on after a restart: %q", text)
	}
	select {
	case <-heard:
	case <-ctx.Done():
		t.Error("the chat did not hear of the result")
	}
	host.haveVersion("1.1.0", "1.0.0")
	if now := host.accounts(); !maps.Equal(now, accounts) {
		t.Errorf("accounts after the replacement: %v, before it: %v", now, accounts)
	}
	if now := vendors.registry.Downloads(); now != downloads {
		t.Errorf("the new container downloaded %d files again", now-downloads)
	}
	for _, spec := range cliagents.Specs() {
		link := cliagents.Folders{Root: "/root/harness"}.Install(spec.ID, "current")
		if got := strings.TrimSpace(string(manager.Exec(t, ctx, "readlink", link))); got != "1.1.0" {
			t.Errorf("%s leads to %q", link, got)
		}
	}
}

// cliHost asks a Host about its agents, as the apps do.
type cliHost struct {
	*testing.T
	ctx context.Context
	url string
}

type cliAccount struct {
	Account  struct{ ID, CLI string }
	SignedIn bool
	SignIn   *cliagents.SignInAttempt
}

type cliAgents struct {
	CLIs     []cliagents.Program
	Accounts []cliAccount
}

type cliTask struct {
	State, Step string
	Failure     *struct{ Code, Message string }
	Result      *struct{ Content []struct{ Text string } }
}

func (c cliTask) text() string {
	var text strings.Builder
	if c.Result != nil {
		for _, block := range c.Result.Content {
			text.WriteString(block.Text)
		}
	}
	return text.String()
}

func (h cliHost) call(method, path, body string, into any, want ...int) {
	h.Helper()
	request, err := http.NewRequestWithContext(h.ctx, method, h.url+path, strings.NewReader(body))
	if err != nil {
		h.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		h.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	if !slices.Contains(want, response.StatusCode) {
		h.Fatalf("%s %s: %d %s", method, path, response.StatusCode, data)
	}
	if into != nil {
		if err := json.Unmarshal(data, into); err != nil {
			h.Fatalf("%s %s: %v in %s", method, path, err, data)
		}
	}
}

func (h cliHost) agents() (all cliAgents) {
	h.Helper()
	h.call("GET", "/v1/agents", "", &all, http.StatusOK)
	return all
}

// until asks again and again, and reports the last answer if the wanted one never comes.
func (h cliHost) until(what string, reached func() (bool, any)) {
	h.Helper()
	for end := time.Now().Add(3 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		done, last := reached()
		if done {
			return
		}
		if time.Now().After(end) || h.ctx.Err() != nil {
			h.Fatalf("%s did not happen: %+v", what, last)
		}
	}
}

// signInEverywhere adds an account for each CLI, which also installs it. The account of
// OpenCode is the one that the Host makes from the model settings.
func (h cliHost) signInEverywhere() {
	h.Helper()
	for _, cli := range []cliagents.CLI{cliagents.Codex, cliagents.Claude, cliagents.Agy} {
		h.call("POST", "/v1/agents/accounts", fmt.Sprintf(`{"cli":%q,"name":"Synthetic %s"}`, cli, cli), nil, http.StatusCreated)
	}
	coded := map[string]bool{}
	h.until("a login for every agent", func() (bool, any) {
		all := h.agents()
		signedIn := map[string]bool{}
		for _, account := range all.Accounts {
			signedIn[account.Account.CLI] = account.SignedIn
			attempt := account.SignIn
			if attempt == nil {
				continue
			}
			if attempt.State == cliagents.SignInFailed || attempt.State == cliagents.SignInExpired {
				h.Fatalf("%s did not sign in: %+v", account.Account.CLI, *attempt)
			}
			if attempt.State == cliagents.WaitingForYou && attempt.NeedsCode && !coded[attempt.ID] {
				coded[attempt.ID] = true
				h.call("POST", "/v1/agents/sign-ins/"+attempt.ID+"/code", `{"code":"synthetic-code"}`, nil, http.StatusOK)
			}
		}
		for _, spec := range cliagents.Specs() {
			if !signedIn[string(spec.ID)] {
				return false, all
			}
		}
		return true, all
	})
}

// accounts returns the id of each CLI's account, all of which are signed in.
func (h cliHost) accounts() map[cliagents.CLI]string {
	h.Helper()
	ids := map[cliagents.CLI]string{}
	for _, account := range h.agents().Accounts {
		if !account.SignedIn {
			h.Errorf("%s is not signed in", account.Account.CLI)
		}
		ids[cliagents.CLI(account.Account.CLI)] = account.Account.ID
	}
	if len(ids) != len(cliagents.Specs()) {
		h.Fatalf("accounts: %v", ids)
	}
	return ids
}

func (h cliHost) haveVersion(version, previous string) {
	h.Helper()
	h.until("version "+version+" of every agent", func() (bool, any) {
		all := h.agents().CLIs
		return len(all) == len(cliagents.Specs()) && !slices.ContainsFunc(all, func(cli cliagents.Program) bool {
			return cli.Version != version || cli.Previous != previous
		}), all
	})
}

func (h cliHost) taskIs(id, what string, reached func(cliTask) bool) (task cliTask) {
	h.Helper()
	h.until("the task being "+what, func() (bool, any) {
		task = cliTask{}
		h.call("GET", "/v1/agents/tasks/"+id, "", &task, http.StatusOK)
		if task.Failure != nil {
			h.Fatalf("the task is %s: %+v", task.State, *task.Failure)
		}
		return reached(task), task
	})
	return task
}

// cliVendors stands in for the places that CLIs come from. A Host reaches them through a
// proxy, at the vendors' own addresses.
type cliVendors struct {
	registry    *clifixture.Registry
	arch        string
	player      string // the program that plays recordings
	certificate []byte
	proxy       int // its port
}

const cliArchives = "storage.example" // where agy's manifest says that the program is

func newCLIVendors(t *testing.T, system, arch string) *cliVendors {
	t.Helper()
	v := &cliVendors{registry: clifixture.NewRegistry(t), arch: arch}

	file := filepath.Join(t.TempDir(), "player")
	build := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-ldflags=-s -w", "-o", file, "./internal/testsupport/clifixture/program")
	build.Dir = "../.."
	build.Env = append(os.Environ(), "GOOS="+system, "GOARCH="+arch, "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the player: %v\n%s", err, output)
	}
	player, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	v.player = string(player)

	hosts := []string{"registry.npmjs.org", cliArchives}
	for _, spec := range cliagents.Specs() {
		for _, address := range []string{spec.Latest, spec.Manifest} {
			if at, err := url.Parse(address); err != nil {
				t.Fatal(err)
			} else if at.Host != "" {
				hosts = append(hosts, at.Host)
			}
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Kami test vendors"}, DNSNames: hosts, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	v.certificate = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	vendors := httptest.NewUnstartedServer(&httputil.ReverseProxy{Transport: v.registry.Client.Transport, Rewrite: func(r *httputil.ProxyRequest) {
		r.Out.URL.Scheme, r.Out.URL.Host = "https", r.In.Host
	}})
	vendors.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	vendors.StartTLS()
	t.Cleanup(vendors.Close)

	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	proxy := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Everything else goes where it was meant to go, as in the other Docker tests.
		target := r.Host
		if slices.Contains(hosts, r.URL.Hostname()) {
			target = vendors.Listener.Addr().String()
		}
		tunnel(w, r, target)
	})}
	go func() { _ = proxy.Serve(listener) }()
	t.Cleanup(func() { _ = proxy.Close() })
	v.proxy = listener.Addr().(*net.TCPAddr).Port
	return v
}

// tunnel answers CONNECT, the only thing that a client of https asks of a proxy.
func tunnel(w http.ResponseWriter, r *http.Request, target string) {
	if r.Method != http.MethodConnect {
		http.Error(w, "only CONNECT", http.StatusMethodNotAllowed)
		return
	}
	far, err := (&net.Dialer{Timeout: 30 * time.Second}).DialContext(r.Context(), "tcp", target)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer far.Close()
	near, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer near.Close()
	if _, err := io.WriteString(near, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	ended := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(far, buffered); ended <- struct{}{} }()
	go func() { _, _ = io.Copy(near, far); ended <- struct{}{} }()
	<-ended
}

// image makes a Host image that trusts the vendors' certificate and uses their proxy.
func (v *cliVendors) image(t *testing.T, ctx context.Context, base string) string {
	t.Helper()
	stage, tag := t.TempDir(), "kami/cli-agents-test:"+uuid.NewString()
	recipe := fmt.Sprintf("FROM %s\nCOPY vendors.crt /tmp/vendors.crt\nRUN cat /tmp/vendors.crt >> /etc/ssl/certs/ca-certificates.crt\nENV HTTPS_PROXY=http://host.docker.internal:%d\n", base, v.proxy)
	for name, content := range map[string][]byte{"Dockerfile": []byte(recipe), "vendors.crt": v.certificate} {
		if err := os.WriteFile(filepath.Join(stage, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	docker := dockerapi.Client{}
	if _, err := docker.Run(ctx, nil, "build", "--pull=false", "--tag", tag, stage); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if _, err := docker.Run(cleanup, nil, "image", "rm", tag); err != nil {
			t.Errorf("remove fixture image: %v", err)
		}
	})
	return tag
}

// publish offers a version of all four CLIs, each in the way of its vendor.
func (v *cliVendors) publish(t *testing.T, version string) {
	t.Helper()
	const npm = "https://registry.npmjs.org/"
	platform := map[string]string{"amd64": "linux-x64", "arm64": "linux-arm64"}[v.arch]
	for _, spec := range cliagents.Specs() {
		program, err := spec.Program("", v.arch)
		if err != nil {
			t.Fatal(err)
		}
		program = strings.TrimPrefix(program, "package/")
		files := map[string]clifixture.File{program: {Program: true, Content: strings.NewReplacer("@CLI@", string(spec.ID), "@VERSION@", version).Replace(standInCLI)}}
		switch spec.ID {
		case cliagents.Codex:
			beside := path.Dir(program)
			files[path.Join(beside, "player")] = clifixture.File{Program: true, Content: v.player}
			files[path.Join(beside, "task.1.jsonl")] = clifixture.File{Content: codexInterrupted}
			files[path.Join(beside, "task.2.jsonl")] = clifixture.File{Content: codexContinues}
			v.registry.Publish(spec.Package, version+"-"+platform, files)
			v.registry.Answer(npm+spec.Package+"/latest", map[string]string{"version": version})
		case cliagents.Claude:
			v.registry.Publish(spec.Package+"-"+platform, version, files)
			v.registry.Answer(npm+spec.Package+"/latest", map[string]string{"version": version})
		case cliagents.OpenCode:
			if v.arch == "amd64" {
				platform += "-baseline"
			}
			v.registry.Publish(spec.Package+"-"+platform, version, files)
			v.registry.Answer(spec.Latest, map[string]any{"distribution": "npm", "version": version, "metadata": map[string]string{"package": spec.Package}})
		case cliagents.Agy:
			address := "https://" + cliArchives + "/" + version + "/cli.tar.gz"
			v.registry.Answer(strings.ReplaceAll(spec.Manifest, "{arch}", v.arch), map[string]string{"version": version, "url": address, "sha512": v.registry.Offer(address, clifixture.Archive(files, ""))})
		default:
			t.Fatalf("no stand-in for %s", spec.ID)
		}
	}
}

const cliReport = "The report is finished."

// codexInterrupted is Codex at work on a task until Kami stops, in the form of clifixture.
const codexInterrupted = `{"in":{"id":1,"jsonrpc":"2.0","method":"initialize","params":"$_"}}
{"out":{"id":1,"result":{"userAgent":"stand-in"}}}
{"in":{"jsonrpc":"2.0","method":"initialized"}}
{"in":{"id":2,"jsonrpc":"2.0","method":"thread/start","params":{"...":true}}}
{"out":{"id":2,"result":{"thread":{"id":"report-thread"}}}}
{"in":{"id":3,"jsonrpc":"2.0","method":"turn/start","params":{"threadId":"report-thread","clientUserMessageId":"$message","...":true}}}
{"out":{"id":3,"result":{"turn":{"id":"turn-1"}}}}
{"out":{"method":"turn/started","params":{"threadId":"report-thread","turn":{"id":"turn-1"}}}}
{"out":{"method":"item/completed","params":{"threadId":"report-thread","turnId":"turn-1","item":{"type":"userMessage","id":"u1","clientId":"$message"}}}}
{"out":{"method":"item/started","params":{"threadId":"report-thread","turnId":"turn-1","item":{"type":"commandExecution","id":"c1","command":"make report"}}}}
{"in":{"id":4,"jsonrpc":"2.0","method":"turn/interrupt","params":{"threadId":"report-thread","turnId":"turn-1"}}}
{"out":{"id":4,"result":{}}}
{"out":{"method":"turn/completed","params":{"threadId":"report-thread","turn":{"id":"turn-1","status":"interrupted"}}}}
`

// codexContinues is Codex in the next container. It knows the conversation, and would refuse
// a new one or the first message once more.
const codexContinues = `{"in":{"id":1,"jsonrpc":"2.0","method":"initialize","params":"$_"}}
{"out":{"id":1,"result":{"userAgent":"stand-in"}}}
{"in":{"jsonrpc":"2.0","method":"initialized"}}
{"in":{"id":2,"jsonrpc":"2.0","method":"thread/resume","params":{"threadId":"report-thread","...":true}}}
{"out":{"id":2,"result":{"thread":{"id":"report-thread"}}}}
{"in":{"id":3,"jsonrpc":"2.0","method":"thread/turns/list","params":{"threadId":"report-thread","...":true}}}
{"out":{"id":3,"result":{"data":[{"id":"turn-1","status":"interrupted","completedAt":1798181570,"items":[]}]}}}
{"in":{"id":4,"jsonrpc":"2.0","method":"turn/start","params":{"threadId":"report-thread","clientUserMessageId":"$message","input":[{"type":"text","text":"$text","text_elements":[]}],"...":true}}}
{"out":{"id":4,"result":{"turn":{"id":"turn-2"}}}}
{"out":{"method":"turn/started","params":{"threadId":"report-thread","turn":{"id":"turn-2"}}}}
{"out":{"method":"item/completed","params":{"threadId":"report-thread","turnId":"turn-2","item":{"type":"userMessage","id":"u2","clientId":"$message"}}}}
{"out":{"method":"item/completed","params":{"threadId":"report-thread","turnId":"turn-2","item":{"type":"agentMessage","id":"a1","text":"` + cliReport + ` I was told: $text"}}}}
{"out":{"method":"turn/completed","params":{"threadId":"report-thread","turn":{"id":"turn-2","status":"completed"}}}}
`

// standInCLI is each of the four CLIs as far as installing and signing in go. For a task,
// which is when it gets Kami's tools, Codex plays its next recording.
const standInCLI = `#!/usr/bin/python3
import json, os, socketserver, sys
from http.server import BaseHTTPRequestHandler

cli, arguments = "@CLI@", sys.argv[1:]
if "--version" in arguments:
    print("@VERSION@")
    sys.exit()


def say(value):
    print(json.dumps(value, separators=(",", ":")), flush=True)


def lines():
    for line in iter(sys.stdin.readline, ""):
        yield json.loads(line)


login = {
    "codex": os.path.join(os.environ.get("CODEX_HOME", ""), "auth.json"),
    "claude": os.path.join(os.environ.get("CLAUDE_CONFIG_DIR", ""), ".credentials.json"),
    "agy": os.path.join(os.environ["HOME"], ".gemini/antigravity-cli/oauth-token"),
}.get(cli)


def sign_in():
    os.makedirs(os.path.dirname(login), exist_ok=True)
    with open(login, "w") as file:
        file.write("synthetic")


def sign_in_with_code():
    print("Sign in at https://vendor.example/sign-in", flush=True)
    if sys.stdin.readline().strip() != "synthetic-code":
        sys.exit("Error: wrong code")
    sign_in()


def codex():
    if any("mcp_servers.kami" in argument for argument in arguments):
        beside = os.path.dirname(os.path.abspath(__file__))
        for number in "12":
            try:
                os.mkdir(os.path.join(os.environ["CODEX_HOME"], "played-" + number))
            except FileExistsError:
                continue
            os.environ["CLIFIXTURE_RECORDING"] = os.path.join(beside, "task." + number + ".jsonl")
            os.execv(os.path.join(beside, "player"), ["codex"] + arguments)
        sys.exit("Codex was started more often than recorded")
    signed_in = os.path.exists(login)
    for request in lines():
        method = request["method"]
        if "id" not in request:
            continue
        answers = {
            "initialize": {"userAgent": "stand-in"},
            "account/login/start": {"type": "chatgptDeviceCode", "loginId": "L", "verificationUrl": "https://vendor.example/device", "userCode": "ABCD-EFGH"},
            "account/read": {"account": {"type": "chatgpt", "email": "codex@example.com", "planType": "plus"} if signed_in else None, "userId": "synthetic"},
            "account/rateLimits/read": {"rateLimits": {"limitId": "codex", "planType": "plus", "primary": {"usedPercent": 10, "windowDurationMins": 300, "resetsAt": 4000000000}}},
            "model/list": {"data": [{"id": "first", "displayName": "First"}]},
        }
        if method not in answers:
            say({"id": request["id"], "error": {"code": -32601, "message": "the stand-in has no " + method}})
            continue
        say({"id": request["id"], "result": answers[method]})
        if method == "account/login/start":  # Somebody enters the code on the page at once.
            sign_in()
            signed_in = True
            say({"method": "account/login/completed", "params": {"loginId": "L", "success": True, "error": None}})


def claude():
    if arguments[:2] == ["auth", "login"]:
        return sign_in_with_code()
    if arguments[:2] == ["auth", "status"]:
        return say({"loggedIn": os.path.exists(login), "email": "claude@example.com", "orgId": "synthetic", "subscriptionType": "max"})
    for line in lines():
        if line["type"] == "control_request":
            answer = {"models": [{"value": "default", "displayName": "Default"}], "subscription_type": "max", "rate_limits_available": False}
            say({"type": "control_response", "response": {"subtype": "success", "request_id": line["request_id"], "response": answer}})
        elif line["type"] == "user":
            session = arguments[arguments.index("--session-id") + 1]
            folder = os.path.join(os.path.dirname(login), "projects", "-work")
            os.makedirs(folder, exist_ok=True)
            with open(os.path.join(folder, session + ".jsonl"), "a") as record:
                record.write(json.dumps({"type": "user", "uuid": line["uuid"], "turnOrigin": "sdk", "message": line["message"]}, separators=(",", ":")) + "\n")
            say({"type": "system", "subtype": "init", "session_id": session})
            say({**line, "session_id": session, "isReplay": True})
            say({"type": "result", "subtype": "success", "is_error": True, "result": "Not logged in", "session_id": session})


def agy():
    if "--status" in arguments:
        return None if os.path.exists(login) else sys.exit("Error: not signed in")
    if arguments[:1] == ["login"]:
        return sign_in_with_code()
    if arguments != ["acp"]:
        sys.exit("Error: the stand-in cannot do this")
    for request in lines():
        if request["method"] == "initialize":
            say({"jsonrpc": "2.0", "id": request["id"], "result": {"protocolVersion": 1}})
        elif "id" in request:
            say({"jsonrpc": "2.0", "id": request["id"], "error": {"code": -32601, "message": "the stand-in has no " + request["method"]}})


class OpenCode(BaseHTTPRequestHandler):
    def do_GET(self):
        operations = ["post /api/session", "post /api/session/{sessionID}/prompt", "post /api/session/{sessionID}/interrupt",
                      "post /api/session/{sessionID}/model", "get /api/session/{sessionID}/message", "get /api/event"]
        answers = {
            "/api/info": {"version": "@VERSION@"},
            "/openapi.json": {"paths": {path: {method: {}} for method, path in (operation.split() for operation in operations)}},
            "/api/model": {"data": [{"id": "first", "providerID": "kami-fixture", "name": "First"}]},
            "/api/credential": {"data": []},
        }
        data = json.dumps(answers.get(self.path, {"data": None})).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *_):
        pass


def opencode():
    with socketserver.ThreadingTCPServer(("127.0.0.1", 0), OpenCode) as server:
        print("server listening on http://127.0.0.1:%d" % server.server_address[1], flush=True)
        server.serve_forever()


{"codex": codex, "claude": claude, "agy": agy, "opencode": opencode}[cli]()
`
