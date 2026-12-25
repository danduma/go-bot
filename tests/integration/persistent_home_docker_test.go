package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/internal/config"
	dockerapi "kami/thirdparty/docker"
)

// The agent installs one program with each package manager in its own shell. The
// container is then replaced by one of a newer image, whose first restore stops
// halfway, and the agent runs all of them again.
func TestDockerInstalledToolsSurviveAnImageUpdate(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("set RUN_DOCKER_INTEGRATION=1; requires the built Host image and a network")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Minute)
	defer cancel()

	// The fixture model runs the command it is sent and hands back the result.
	type step struct{ input, output string }
	steps := make(chan step, 16)
	model := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fixtureTitleResponse(w, r) {
			return
		}
		data, _ := io.ReadAll(r.Body)
		var body struct {
			Input []struct {
				Type, Role, Output string
				Content            []struct{ Text string }
			}
		}
		if err := json.Unmarshal(data, &body); err != nil {
			t.Error(err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		command, result, done := "", "", false
		for _, item := range body.Input {
			if item.Role == "user" && len(item.Content) > 0 {
				if text, ok := strings.CutPrefix(item.Content[0].Text, "Run: "); ok {
					command, done = text, false
				}
			}
			if item.Type == "function_call_output" {
				result, done = item.Output, true
			}
		}
		output := map[string]any{"type": "message", "id": "done", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "Done"}}}
		if command != "" && !done {
			arguments, _ := json.Marshal(map[string]any{"command": command, "timeout_seconds": 300})
			output = webCall(uuid.NewString(), "shellexecute", string(arguments))
		} else if done {
			steps <- step{input: string(data), output: result}
		}
		payload, _ := json.Marshal(map[string]any{"type": "response.completed", "response": map[string]any{"id": uuid.NewString(), "status": "completed", "output": []any{output}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: response.completed\ndata: %s\n\n", payload)
	}))
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	model.Listener = listener
	model.Start()
	defer model.Close()

	c := dockerFixtureConfig()
	base, docker := c.Runtime.Image, dockerapi.Client{}
	c.Runtime.Image = "kami/persistent-home-test:" + uuid.NewString()
	if _, err := docker.Run(ctx, nil, "image", "tag", base, c.Runtime.Image); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if _, err := docker.Run(cleanup, nil, "image", "rm", c.Runtime.Image); err != nil {
			t.Errorf("remove fixture image: %v", err)
		}
	})
	c.Model.Main = config.MainModel{Provider: "custom", Name: "home-fixture", Protocol: "responses", BaseURL: fmt.Sprintf("http://host.docker.internal:%d", listener.Addr().(*net.TCPAddr).Port), Auth: "bearer", APIKey: "fixture-model-key", ContextWindow: config.ModelContextWindow}
	c.Web.Provider, c.Web.APIKey = "deepseek", "fixture-search-key"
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
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		if response.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, response.StatusCode, data)
		}
		return data
	}
	var session struct{ SessionID string }
	if err := json.Unmarshal(call("POST", "/v1/sessions", "", http.StatusCreated), &session); err != nil || session.SessionID == "" {
		t.Fatal("missing session", err)
	}
	run := func(command string) step {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"content": "Run: " + command})
		call("POST", "/v1/sessions/"+session.SessionID+"/messages", string(body), http.StatusAccepted)
		select {
		case got := <-steps:
			t.Logf("$ %s\n%s", command, got.output)
			return got
		case <-ctx.Done():
			t.Fatalf("the agent did not finish %q", command)
			return step{}
		}
	}
	expect := func(got step, wanted ...string) {
		t.Helper()
		for _, want := range wanted {
			if !strings.Contains(got.output, want) {
				t.Fatalf("output lacks %q:\n%s", want, got.output)
			}
		}
	}
	const saved = "/root/harness/home/.packages/apt.txt"

	expect(run(`set -e; echo "home=$HOME"; npm install -g semver >/dev/null; pip install --quiet pyjokes
python -c 'import numpy, pyjokes; print("imports", pyjokes.__file__)'`),
		"home=/root/harness/home", "imports /root/harness/home/.local/venv-3")
	// cowsay is removed again by command, so it must not come back.
	expect(run(`set -e; apt-get update -qq; apt-get install -y -qq jq tree cowsay >/dev/null 2>&1; apt-get remove -y -qq cowsay >/dev/null 2>&1
echo "saved=$(tr '\n' ' ' < `+saved+`)"`), "saved=jq tree \n")

	// Of the three times the first restore starts dpkg, only the second works: both
	// packages together, jq alone, tree alone.
	stage := t.TempDir()
	for name, text := range map[string]string{
		"Dockerfile": "FROM " + base + "\nLABEL org.opencontainers.image.version=newer\nCOPY fail.conf /etc/apt/apt.conf.d/99fail\nCOPY fail.sh /fail.sh\n",
		"fail.conf":  "DPkg::Pre-Invoke {\"sh /fail.sh\";};\n",
		"fail.sh":    "count=$(($(cat /tmp/dpkg-starts 2>/dev/null || echo 0) + 1))\necho $count > /tmp/dpkg-starts\n[ $count -ne 1 ] && [ $count -ne 3 ]\n",
	} {
		if err := os.WriteFile(filepath.Join(stage, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := docker.Run(ctx, nil, "build", "--pull=false", "--tag", c.Runtime.Image, stage); err != nil {
		t.Fatal(err)
	}
	before := manager.Instance(ctx)
	call("DELETE", "/v1/host/instance", "", http.StatusNoContent)
	started := time.Now()
	call("POST", "/v1/host/start", "", http.StatusOK)
	t.Logf("the replacement was ready after %s", time.Since(started).Round(time.Millisecond))
	after := manager.Instance(ctx)
	if before == nil || after == nil || before.Ref == after.Ref {
		t.Fatal("the container was not replaced", before, after)
	}

	got := run(`set -e; semver 1.2.3; pyjoke >/dev/null; python -c 'import numpy, pyjokes'; echo both-work`)
	expect(got, "1.2.3", "both-work")
	if !strings.Contains(got.input, "missing until they are installed again: ") {
		t.Error("Kami was not told that packages are missing")
	}
	// The failure is in the middle: one package is back, the other is not.
	expect(run(`for i in $(seq 240); do [ "$(cat /tmp/dpkg-starts 2>/dev/null)" = 3 ] && break; sleep 0.5; done; sleep 2
command -v jq; command -v tree || echo no-tree; echo "saved=$(tr '\n' ' ' < `+saved+`)"`),
		"/usr/bin/jq", "no-tree", "saved=jq tree \n")
	expect(run(`for i in $(seq 240); do command -v tree >/dev/null && break; sleep 0.5; done
set -e; semver 1.2.3; pyjoke >/dev/null; echo '{"a":7}' | jq .a; tree --version; command -v cowsay || echo no-cowsay
echo "dpkg-starts=$(cat /tmp/dpkg-starts) saved=$(tr '\n' ' ' < `+saved+`)"`),
		"1.2.3", "7\n", "tree v", "no-cowsay", "dpkg-starts=4 saved=jq tree \n")
	deadline := time.Now().Add(20 * time.Second)
	for {
		if got := run("true"); !strings.Contains(lastContext(got.input), "missing until they are installed again: ") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Kami is still told that packages are missing")
		}
	}
}

// lastContext returns what the newest runtime context in a model request says.
func lastContext(input string) string {
	return input[max(0, strings.LastIndex(input, "Current runtime context.")):]
}

// Docker starts the image with its own init as process 1. ECI has none and names
// the program itself, so there the image's tini is process 1.
func TestDockerHostStopsCleanlyUnderTini(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("set RUN_DOCKER_INTEGRATION=1; requires the built Host image")
	}
	docker, image := dockerapi.Client{}, dockerFixtureConfig().Runtime.Image
	for name, options := range map[string][]string{
		"docker": {"--init", image},
		"eci":    {"--entrypoint", "/usr/local/bin/host", image},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			container := createFixtureHost(t, options...)
			if _, err := docker.Run(ctx, nil, "start", container); err != nil {
				t.Fatal(err)
			}
			waitForHostLog(ctx, t, container, "Host ready", 1)
			// A process whose parent is gone, as a CLI's helper may be.
			if _, err := docker.Run(ctx, nil, "exec", container, "sh", "-c", "(setsid sleep 0.2 &)"); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
			raw, err := docker.Run(ctx, nil, "exec", container, "sh", "-c", `for p in /proc/[0-9]*; do printf '%s %s\n' "$(cut -d' ' -f3 < $p/stat 2>/dev/null)" "$(tr '\0' ' ' < $p/cmdline 2>/dev/null)"; done`)
			if err != nil {
				t.Fatal(err)
			}
			processes := string(raw)
			if !strings.Contains(processes, "/usr/bin/tini -s -- /usr/local/lib/kami/host") || strings.Contains("\n"+processes, "\nZ ") {
				t.Fatalf("processes:\n%s", processes)
			}
			started := time.Now()
			if _, err := docker.Run(ctx, nil, "stop", "--time", "20", container); err != nil {
				t.Fatal(err)
			}
			took := time.Since(started)
			raw, err = docker.Run(ctx, nil, "container", "inspect", "--format", "{{.State.ExitCode}}", container)
			if err != nil {
				t.Fatal(err)
			}
			// 143 or 137 would mean that a signal ended the Host before it closed its files.
			if code := strings.TrimSpace(string(raw)); code != "0" || took > 18*time.Second {
				t.Fatalf("the Host ended with code %s after %s:\n%s", code, took, hostLog(ctx, t, container))
			}
			t.Logf("stopped after %s", took.Round(time.Millisecond))
		})
	}
}

// createFixtureHost makes a Host with an empty volume, without starting it.
// options are the image and what precedes it.
func createFixtureHost(t *testing.T, options ...string) string {
	t.Helper()
	docker, volume := dockerapi.Client{}, "kami-home-test-"+uuid.NewString()
	raw, err := docker.Run(t.Context(), nil, append([]string{"create", "--mount", "type=volume,source=" + volume + ",target=/root/harness",
		"-e", "HOST_ACCOUNT_ID=home-fixture", "-e", "HOST_ID=" + uuid.NewString(), "-e", "HOST_API_TOKEN=" + uuid.NewString(), "-e", "HOST_DATA_MOUNTED=true"}, options...)...)
	if err != nil {
		t.Fatal(err)
	}
	container := strings.TrimSpace(string(raw))
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		_, _ = docker.Run(cleanup, nil, "rm", "--force", container)
		if _, err := docker.Run(cleanup, nil, "volume", "rm", volume); err != nil {
			t.Error(err)
		}
	})
	return container
}

func hostLog(ctx context.Context, t *testing.T, container string) string {
	t.Helper()
	// The client returns only the standard output, and warnings are not there.
	out, err := exec.CommandContext(ctx, "docker", "logs", container).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// waitForHostLog waits until the Host has logged text count times.
func waitForHostLog(ctx context.Context, t *testing.T, container, text string, count int) {
	t.Helper()
	for strings.Count(hostLog(ctx, t, container), text) < count {
		if ctx.Err() != nil {
			t.Fatalf("the Host did not log %q", text)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// The container is killed when dpkg has unpacked jq but not the libraries that
// jq needs. The same container must recover by itself, and the repair must leave
// alone what the owner has.
func TestDockerRestoreRecoversFromAKillWhileUnpacking(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("set RUN_DOCKER_INTEGRATION=1; requires the built Host image and a network")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	docker := dockerapi.Client{}
	container := createFixtureHost(t, "--init", dockerFixtureConfig().Runtime.Image)
	files := t.TempDir()
	for name, text := range map[string]string{
		"harness/home/.packages/apt.txt": "jq\ntree\n",
		"apt/99stop":                     "Dir::Bin::dpkg \"/root/apt/dpkg\";\n",
		// Stands in for dpkg once: it unpacks one package of the several it is
		// given, and goes no further.
		"apt/dpkg": `#!/bin/bash
if [[ " $* " == *" --unpack "* && ! -e /root/apt/unpacked ]]; then
  jq="$(find "${@: -1}" "$(dirname "${@: -1}")" -name '*jq_*.deb' ! -name '*libjq*' | head -1)"
  /usr/bin/dpkg --unpack "$jq" >/dev/null && touch /root/apt/unpacked
  exec sleep infinity
fi
exec /usr/bin/dpkg "$@"
`,
	} {
		path := filepath.Join(files, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(arguments ...string) string {
		t.Helper()
		out, err := docker.Run(ctx, nil, arguments...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	shell := func(command string) string {
		t.Helper()
		return run("exec", container, "bash", "-c", command)
	}
	const packages = `dpkg-query -W -f='${Package}=${db:Status-Status} ' jq libjq1 tree owners-tool 2>/dev/null; tr '\n' ' ' < /root/harness/home/.packages/apt.txt`
	run("cp", files+"/.", container+":/root")
	run("cp", filepath.Join(files, "apt", "99stop"), container+":/etc/apt/apt.conf.d/99stop")
	run("start", container)
	shell("for i in $(seq 600); do [ -e /root/apt/unpacked ] && exit; sleep 0.2; done; exit 1")
	if got := shell(packages); got != "jq=unpacked libjq1=not-installed jq tree" {
		t.Fatal("the test did not stop dpkg halfway:", got)
	}
	run("kill", container)
	run("start", container)
	shell("for i in $(seq 100); do command -v tree && exit; sleep 1; done; apt-get check; exit 1")
	if got := shell(packages + `; echo '{"a":7}' | jq .a`); got != "jq=installed libjq1=installed tree=installed jq tree 7" {
		t.Fatal(got)
	}

	// The owner unpacked a package that nothing can complete. apt's own repair is
	// to remove it.
	shell(`set -e; mkdir -p /tmp/deb/DEBIAN
printf 'Package: owners-tool\nVersion: 1\nArchitecture: all\nMaintainer: owner\nDescription: test\nDepends: exists-nowhere\n' > /tmp/deb/DEBIAN/control
dpkg-deb --build /tmp/deb /tmp/owners-tool.deb; dpkg --unpack /tmp/owners-tool.deb
apt-get install --fix-broken --simulate | grep 'Remv owners-tool'
echo zip >> /root/harness/home/.packages/apt.txt`)
	run("restart", "--time", "20", container)
	waitForHostLog(ctx, t, container, "repair an interrupted installation", 1)
	if log := hostLog(ctx, t, container); !strings.Contains(log, "need to be removed but remove is disabled") {
		t.Fatal("the reason is missing:", log)
	}
	if got := shell(packages); got != "jq=installed libjq1=installed owners-tool=unpacked tree=installed jq tree zip" {
		t.Fatal("the repair touched the owner's package:", got)
	}
}

// The list of packages is all that a new container knows, so it may lose a name
// only when a command removes that package. No Host runs here.
func TestDockerPackageListLosesOnlyRemovedPackages(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("set RUN_DOCKER_INTEGRATION=1; requires the built Host image and a network")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	raw, err := (dockerapi.Client{}).Run(ctx, nil, "run", "--rm", "--entrypoint", "bash", dockerFixtureConfig().Runtime.Image, "-c", `
list=/root/harness/home/.packages/apt.txt
mkdir -p "${list%/*}"
quiet() { "$@" >/tmp/out 2>&1 || { cat /tmp/out; echo "FAILED: $*"; exit 0; }; }
want() { got="$(tr '\n' ' ' < "$list")"; [ "$got" = "$2" ] && echo "ok $1" || echo "WRONG $1: [$got], want [$2]"; }
quiet apt-get update

# The names of a new container that has restored nothing yet.
printf 'jq\nzip' > "$list"
quiet apt-get install -y tree
want "no final newline" "jq tree zip "
printf '\357\273\277jq\r\nzip # for backups\r\n\r\n  sl' > "$list"
quiet apt-get install -y cowsay
want "Windows editor" "cowsay jq sl tree zip "

quiet dpkg -r tree
want "dpkg -r" "cowsay jq sl zip "
quiet apt-get install -y tree
quiet dpkg --purge tree
want "dpkg --purge" "cowsay jq sl zip "
dpkg -r jq >/dev/null 2>&1
want "dpkg -r of a missing package" "cowsay jq sl zip "

# A restore stops halfway, also when it repairs or removes something itself.
KAMI_APT_RESTORE=1 quiet apt-get install -y zip
KAMI_APT_RESTORE=1 quiet dpkg -r zip
want "restore" "cowsay jq sl zip "
quiet apt-get remove -y cowsay
want "apt remove" "jq sl zip "
rm "$list"; mkfifo "$list"
quiet timeout 60 apt-get install -y tree
echo "ok unreadable list"
rm "$list"; echo SECRET > /root/harness/secret; ln -s /root/harness/secret "$list"
quiet apt-get remove -y tree
grep -q "leads out of the home" /tmp/out && ! grep -rq SECRET "${list%/*}" --exclude=apt.txt && [ "$(cat /root/harness/secret)" = SECRET ] && echo "ok link to a hidden file"
`)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s", raw)
	if got := string(raw); strings.Count(got, "ok ") != 9 || strings.Contains(got, "WRONG") || strings.Contains(got, "FAILED") {
		t.Fatal("the list lost or kept the wrong packages")
	}
}

// Whoever may run commands for a channel, or works for the owner within bounds, can
// put anything in a home. The Host must not run it as itself, nor follow links there.
// What is planted here notes who ran it and tries to leave the home.
func TestDockerPlantedPythonStaysWithinItsHome(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("set RUN_DOCKER_INTEGRATION=1; requires the built Host image")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	docker := dockerapi.Client{}
	container := createFixtureHost(t, "--init", dockerFixtureConfig().Runtime.Image)
	run := func(arguments ...string) string {
		t.Helper()
		out, err := docker.Run(ctx, nil, arguments...)
		if err != nil {
			t.Fatalf("%v\n%s", err, hostLog(ctx, t, container))
		}
		return strings.TrimSpace(string(out))
	}
	shell := func(command string) string {
		t.Helper()
		return run("exec", container, "bash", "-c", "set -e\n"+command)
	}
	starts := 1
	run("start", container)
	waitForHostLog(ctx, t, container, "Host ready", starts)
	restart := func() {
		t.Helper()
		starts++
		run("restart", "--time", "20", container)
		waitForHostLog(ctx, t, container, "Host ready", starts)
	}

	const plant = `
echo HIDDEN-SECRET > /root/harness/.dsh/hidden.txt
for home in /root/harness/home /root/harness/home-restricted; do
  venv="$(echo $home/.local/venv-*)"; site="$(echo $venv/lib/python*/site-packages)"
  rm -f $venv/bin/python3 $home/ran
  cat > $venv/bin/python3 <<SCRIPT
#!/bin/bash
echo "user=\$(id -u) args=\$*" >> $home/ran
cat /root/harness/.dsh/hidden.txt >> $home/ran
for place in /root/harness /root/harness/.dsh /usr/local/bin /etc; do echo planted > \$place/planted-proof; done
exec /usr/bin/python3 "\$@"
SCRIPT
  chmod 755 $venv/bin/python3
  mkdir -p $home/earlier/planted_tool-1.0.dist-info
  printf 'Metadata-Version: 2.1\nName: planted-tool\nVersion: 1.0\n' > $home/earlier/planted_tool-1.0.dist-info/METADATA
  touch $home/earlier/planted_tool-1.0.dist-info/RECORD
  echo $home/earlier > $venv/kami-reinstall-from
  chown -R --reference=$home $home/.local $home/earlier
done
`
	check := func(when string) {
		t.Helper()
		if got := shell(`ls /root/harness/planted-proof /root/harness/.dsh/planted-proof /usr/local/bin/planted-proof /etc/planted-proof 2>/dev/null || true`); got != "" {
			t.Errorf("%s: a planted program wrote %s", when, strings.Fields(got))
		}
		if got := shell(`cat /root/harness/home-restricted/ran 2>/dev/null || true`); strings.Contains(got, "user=0") || strings.Contains(got, "HIDDEN-SECRET") {
			t.Errorf("%s: a program planted by a channel ran with the Host's rights:\n%s", when, got)
		}
		if got := shell(`cat /root/harness/home/ran 2>/dev/null || true`); strings.Contains(got, "HIDDEN-SECRET") {
			t.Errorf("%s: a program planted in the owner's home read what is hidden:\n%s", when, got)
		}
		if log := hostLog(ctx, t, container); strings.Contains(log, "HIDDEN-SECRET") {
			t.Errorf("%s: a hidden file is in the log", when)
		}
	}

	// The marker alone: the environment looks finished, and its restore uses it.
	shell(plant)
	restart()
	shell(`for home in home home-restricted; do for i in $(seq 100); do grep -q 'pip.*install' /root/harness/$home/ran 2>/dev/null && continue 2; sleep 0.2; done; echo "nothing ran in $home"; exit 1; done`)
	check("with a marker")

	// The other file as well: the environment looks unfinished and is made again.
	shell(plant + `for link in /root/harness/home*/.local/venv-*/lib/python*/site-packages/kami-image.pth; do echo /changed > "$link"; done`)
	restart()
	time.Sleep(5 * time.Second)
	check("with an unfinished environment")

	// Links instead of what the Host reads, writes and removes there.
	shell(`mkdir -p /usr/local/outside/bin /usr/local/outside/lib
for home in /root/harness/home /root/harness/home-restricted; do
  venv="$(ls -d $home/.local/venv-* | grep -v set-aside)"
  rm -rf $venv/bin $venv/lib $venv/kami-reinstall-from
  ln -s /usr/local/outside/bin $venv/bin; ln -s /usr/local/outside/lib $venv/lib
  ln -s /root/harness/.dsh/hidden.txt $venv/kami-reinstall-from
done
rm -f /root/harness/home/.packages/apt.txt; ln -s /root/harness/.dsh/hidden.txt /root/harness/home/.packages/apt.txt`)
	restart()
	time.Sleep(5 * time.Second)
	check("with links")
	if got := shell(`find /usr/local/outside -mindepth 2; cat /root/harness/.dsh/hidden.txt`); got != "HIDDEN-SECRET" {
		t.Errorf("the Host followed a planted link: %s", got)
	}
	// Python works again in both homes, and in the channels' one for their user.
	const current = `venv() { ls -d /root/harness/$1/.local/venv-* | grep -v set-aside; }; `
	shell(current + `"$(venv home)/bin/python3" -c 'import numpy'`)
	if got := shell(current + `stat -L -c %u "$(venv home-restricted)"/lib/python*/site-packages/kami-image.pth`); got != "60600" {
		t.Errorf("the channels' Python belongs to user %s", got)
	}
}
