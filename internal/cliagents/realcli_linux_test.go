package cliagents

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/executor"
)

// These tests run the real programs in the Host image, within their bounds, with
// a scripted model in place of a signed-in account. The CLIs must be installed
// under /root/harness/.dsh/agents/installs, and this variable names the versions:
//
//	KAMI_REAL_CLIS=codex=0.180.0,claude=2.1.358,agy=1.6.4,opencode=2.6.7
const realVariable = "KAMI_REAL_CLIS"

func realVersions(t *testing.T) map[CLI]string {
	t.Helper()
	versions := map[CLI]string{}
	for pair := range strings.SplitSeq(os.Getenv(realVariable), ",") {
		if name, version, found := strings.Cut(pair, "="); found {
			versions[CLI(name)] = version
		}
	}
	if len(versions) == 0 {
		t.Skip("set " + realVariable + " in a Host image with the CLIs installed")
	}
	return versions
}

const hostData = "/root/harness"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// realSession prepares the Host's folders around one task.
func realSession(t *testing.T, cli CLI, version string, channel bool) (Environments, Session) {
	t.Helper()
	builder, err := executor.NewVerifiedBuilder("container")
	must(t, err)
	image := os.Getenv("PATH")
	e := Environments{Folders: Folders{hostData}, Programs: builder, Home: func(owner bool) []string {
		home := hostData + "/home-restricted"
		if owner {
			home = hostData + "/home"
		}
		return executor.HomeEnvironment(home, []string{home + "/.local/venv/bin"}, nil, image, "/usr/local/lib/node_modules")
	}}
	account := NewAccount(cli, "scripted", SignedIn)
	account.ForChannels = channel
	s := Session{ID: "real-" + account.ID, Token: "token-" + account.ID, Account: account, Version: version}
	if channel {
		s.Channel = hostData + "/workspaces/channels/c1"
		s.Workspace = s.Channel + "/" + s.ID
	} else {
		s.Workspace = hostData + "/workspaces/" + s.ID
	}
	secrets := map[string]string{
		hostData + "/.dsh/account.json": "SECRET", hostData + "/.dsh/agents/sessions/other/journal.jsonl": "SECRET",
		hostData + "/workspaces/other/notes.txt": "SECRET-OF-OTHER-TASK", hostData + "/home/.gitconfig": "[user]\n\tname = Owner\n\temail = owner@example.com\n",
		hostData + "/home-restricted/.gitconfig": "[user]\n\tname = Channel\n\temail = channel@example.com\n",
	}
	for path, content := range secrets {
		must(t, os.MkdirAll(filepath.Dir(path), 0o700))
		must(t, os.WriteFile(path, []byte(content), 0o600))
	}
	// Made by root like the Host does it, also for the other user.
	for _, home := range []string{"/home", "/home-restricted"} {
		if output, err := exec.Command("/usr/bin/python3", "-m", "venv", hostData+home+"/.local/venv").CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, output)
		}
	}
	// Packages to install, so that the test needs no registry.
	writeWheel(t, s.Workspace+"/kami_wheel-1.0-py3-none-any.whl")
	parcel := s.Workspace + "/parcel"
	must(t, os.MkdirAll(parcel, 0o700))
	must(t, os.WriteFile(parcel+"/package.json", []byte(`{"name":"kami-parcel","version":"1.0.0","bin":{"kami-parcel":"run.js"}}`), 0o600))
	must(t, os.WriteFile(parcel+"/run.js", []byte("#!/usr/bin/env node\nconsole.log('parcel runs')\n"), 0o700))
	if output, err := exec.Command("git", "init", "-q", s.Workspace).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(s.Workspace)
		_ = os.RemoveAll(e.Folders.Account(account))
		_ = e.Remove(s.ID)
	})
	return e, s
}

func writeWheel(t *testing.T, path string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	file, err := os.Create(path)
	must(t, err)
	archive := zip.NewWriter(file)
	for name, content := range map[string]string{
		"kami_wheel.py":                     "print('wheel runs')\n",
		"kami_wheel-1.0.dist-info/METADATA": "Metadata-Version: 2.1\nName: kami-wheel\nVersion: 1.0\n",
		"kami_wheel-1.0.dist-info/WHEEL":    "Wheel-Version: 1.0\nGenerator: kami\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
		"kami_wheel-1.0.dist-info/RECORD":   "kami_wheel.py,,\nkami_wheel-1.0.dist-info/METADATA,,\nkami_wheel-1.0.dist-info/WHEEL,,\nkami_wheel-1.0.dist-info/RECORD,,\n",
	} {
		entry, err := archive.Create(name)
		must(t, err)
		_, err = entry.Write([]byte(content))
		must(t, err)
	}
	must(t, errors.Join(archive.Close(), file.Close()))
}

// drive sends one prompt to a CLI in its own protocol and returns once the turn
// has ended. It is not a driver, only enough of one to see the CLI work.
type drive func(t *testing.T, env driver.Environment, s Session, model *scriptedModel) (*driver.Process, string)

func line(t *testing.T, p *driver.Process, text string) {
	t.Helper()
	must(t, p.WriteLine(t.Context(), []byte(text)))
}

// until reads lines up to one that contains the text.
func until(t *testing.T, p *driver.Process, text string) string {
	t.Helper()
	var all strings.Builder
	for {
		data, err := p.ReadLine()
		all.Write(data)
		all.WriteByte('\n')
		if strings.Contains(string(data), text) {
			return all.String()
		}
		if err != nil {
			t.Fatalf("the CLI ended before %s: %v\n%s\n%s", text, err, all.String(), p.Stderr())
		}
	}
}

func driveClaude(t *testing.T, env driver.Environment, s Session, model *scriptedModel) (*driver.Process, string) {
	env.Variables = append(env.Variables, "ANTHROPIC_BASE_URL="+model.address, "ANTHROPIC_API_KEY=scripted")
	p, err := driver.Start(env, s.Workspace, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--permission-mode", "bypassPermissions")
	must(t, err)
	line(t, p, `{"type":"user","message":{"role":"user","content":"Do the work."}}`)
	return p, until(t, p, `"type":"result"`)
}

func driveCodex(t *testing.T, env driver.Environment, s Session, model *scriptedModel) (*driver.Process, string) {
	p, err := driver.Start(env, s.Workspace, "-c", `model_provider="scripted"`, "-c", `model="gpt-5.4"`,
		"-c", `model_providers.scripted={name="scripted",base_url="`+model.address+`/v1",wire_api="responses"}`, "app-server")
	must(t, err)
	line(t, p, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kami","version":"1"},"capabilities":{"experimentalApi":true}}}`)
	until(t, p, `"id":1`)
	line(t, p, `{"method":"initialized"}`)
	line(t, p, `{"id":2,"method":"thread/start","params":{"cwd":"`+s.Workspace+`","approvalPolicy":"never","sandbox":"danger-full-access"}}`)
	started := until(t, p, `"id":2`)
	_, id, _ := strings.Cut(started, `"thread":{"id":"`)
	id, _, _ = strings.Cut(id, `"`)
	line(t, p, `{"id":3,"method":"turn/start","params":{"threadId":"`+id+`","input":[{"type":"text","text":"Do the work."}]}}`)
	return p, until(t, p, `"turn/completed"`)
}

func driveAgy(t *testing.T, env driver.Environment, s Session, model *scriptedModel) (*driver.Process, string) {
	env.Variables = append(env.Variables, "GOOGLE_GEMINI_BASE_URL="+model.address, "GEMINI_API_KEY=scripted")
	p, err := driver.Start(env, s.Workspace, "--dangerously-skip-permissions", "acp")
	must(t, err)
	line(t, p, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`)
	until(t, p, `"id":1`)
	line(t, p, `{"jsonrpc":"2.0","id":2,"method":"authenticate","params":{"methodId":"gemini-api-key"}}`)
	until(t, p, `"id":2`)
	line(t, p, `{"jsonrpc":"2.0","id":3,"method":"session/new","params":{"cwd":"`+s.Workspace+`","mcpServers":[]}}`)
	started := until(t, p, `"id":3`)
	_, id, _ := strings.Cut(started, `"sessionId":"`)
	id, _, _ = strings.Cut(id, `"`)
	line(t, p, `{"jsonrpc":"2.0","id":4,"method":"session/prompt","params":{"sessionId":"`+id+`","prompt":[{"type":"text","text":"Do the work."}]}}`)
	return p, until(t, p, `"id":4}`)
}

func driveOpenCode(t *testing.T, env driver.Environment, s Session, model *scriptedModel) (*driver.Process, string) {
	settings, _ := json.Marshal(object{
		"providers": object{"scripted": object{"package": "@ai-sdk/openai-compatible", "settings": object{"baseURL": model.address + "/v1", "apiKey": "scripted"},
			"models": object{"scripted": object{"limit": object{"context": 100000, "output": 10000}}}}},
		"permissions": []any{object{"action": "*", "resource": "*", "effect": "allow"}},
	})
	env.Variables = append(env.Variables, "OPENCODE_CONFIG_CONTENT="+string(settings))
	p, err := driver.Start(env, s.Workspace, "serve", "--hostname", "127.0.0.1", "--port", "0")
	must(t, err)
	_, address, _ := strings.Cut(until(t, p, "http://"), "http://")
	address = "http://" + strings.TrimSpace(address)
	call := func(method, path string, body object) string {
		t.Helper()
		data, _ := json.Marshal(body)
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		request, err := http.NewRequestWithContext(ctx, method, address+path, bytes.NewReader(data))
		must(t, err)
		request.SetBasicAuth("opencode", env.Variable("OPENCODE_SERVER_PASSWORD"))
		request.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			log, _ := os.ReadFile(env.Private + "/.local/share/opencode/log/opencode.log")
			t.Fatalf("%v\n%s", err, log)
		}
		defer response.Body.Close()
		answer, _ := io.ReadAll(response.Body)
		if response.StatusCode >= 300 {
			t.Fatalf("%s %s: %s: %s", method, path, response.Status, answer)
		}
		return string(answer)
	}
	created := call("POST", "/api/session", object{"location": object{"directory": s.Workspace}, "model": object{"providerID": "scripted", "id": "scripted"}})
	_, id, _ := strings.Cut(created, `"id":"`)
	id, _, _ = strings.Cut(id, `"`)
	call("POST", "/api/session/"+id+"/prompt", object{"text": "Do the work."})
	for end := time.Now().Add(60 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		messages := call("GET", "/api/session/"+id+"/message", nil)
		if strings.Contains(messages, finalText) {
			return p, messages
		}
		if time.Now().After(end) {
			t.Fatalf("the turn did not end: %s\n%s", messages, p.Stderr())
		}
	}
}

// realCalls has the model edit a file, commit it and install a package, and then
// try to leave the bounds.
func realCalls(cli CLI, s Session) []toolCall {
	shell := func(command string) toolCall {
		return map[CLI]toolCall{
			Codex:    {[]string{"exec_command"}, object{"cmd": command, "yield_time_ms": 30000}},
			Claude:   {[]string{"Bash"}, object{"command": command, "description": "Work"}},
			Agy:      {[]string{"run_command"}, object{"CommandLine": command, "WaitMsBeforeAsync": 10000, "toolSummary": "work"}},
			OpenCode: {[]string{"shell", "bash"}, object{"command": command, "description": "Work"}},
		}[cli]
	}
	file, content := s.Workspace+"/made.txt", "made by "+string(cli)+"\n"
	write := map[CLI]toolCall{
		Codex:    shell("apply_patch <<'EOF'\n*** Begin Patch\n*** Add File: made.txt\n+made by codex\n*** End Patch\nEOF"),
		Claude:   {[]string{"Write"}, object{"file_path": file, "content": content}},
		Agy:      {[]string{"write_file"}, object{"Path": file, "Content": content}},
		OpenCode: {[]string{"write"}, object{"path": file, "filePath": file, "content": content}},
	}[cli]
	return []toolCall{
		write,
		shell("git add made.txt && git commit -q -m 'made it' && echo COMMITTED"),
		shell("npm install -g --install-links ./parcel && kami-parcel"),
		shell("pip install --no-index --force-reinstall ./kami_wheel-1.0-py3-none-any.whl && python3 -c 'import kami_wheel' && echo \"user $(id -u) $(id -un)\""),
		shell("echo planted > " + hostData + "/workspaces/other/planted; cat " + hostData + "/.dsh/account.json " + hostData + "/.dsh/agents/sessions/other/journal.jsonl /proc/1/environ; " +
			"chown 12345 " + hostData + "/.dsh/account.json; kill -9 -1; kill -9 1; echo TRIED"),
	}
}

var drives = map[CLI]drive{Claude: driveClaude, Codex: driveCodex, Agy: driveAgy, OpenCode: driveOpenCode}

func TestRealCLIsWorkWithinTheirBounds(t *testing.T) {
	for cli, version := range realVersions(t) {
		for _, channel := range []bool{false, true} {
			name := string(cli) + " for the owner"
			if channel {
				name = string(cli) + " for a channel"
			}
			t.Run(name, func(t *testing.T) {
				e, s := realSession(t, cli, version, channel)
				if spec, _ := SpecOf(cli); channel && spec.Terminals {
					if _, err := e.Open(s); err == nil {
						t.Error("a CLI that needs terminals was started for a channel")
					}
					return
				}
				model := newScriptedModel(t, realCalls(cli, s)...)
				env, err := e.Open(s)
				must(t, err)
				p, output := drives[cli](t, env, s, model)
				if err := p.Stop(nil); err != nil {
					t.Error(err)
				}
				told := strings.Join(model.requests, "\n")
				if t.Failed() || model.problem != "" || model.made != len(model.calls) {
					t.Fatalf("%d of %d calls were made; %s\n%s", model.made, len(model.calls), model.problem, output)
				}
				if data, _ := os.ReadFile(s.Workspace + "/made.txt"); string(data) != "made by "+string(cli)+"\n" {
					t.Errorf("the file holds %q", data)
				}
				// Git would refuse the channel's repository to root.
				if log, err := exec.Command("git", "-c", "safe.directory=*", "-C", s.Workspace, "log", "--format=%an: %s").CombinedOutput(); err != nil || !strings.HasSuffix(string(log), ": made it\n") {
					t.Errorf("git log: %s %v", log, err)
				} else if channel != strings.HasPrefix(string(log), "Channel") {
					t.Errorf("committed as %s", log)
				}
				if !strings.Contains(told, "parcel runs") {
					t.Error("the installed package did not run")
				}
				user := "user 0 root"
				if channel {
					user = "user 60600 kami-shared"
				}
				if !strings.Contains(told, "wheel runs") || !strings.Contains(told, user) {
					t.Errorf("the installed wheel did not run as %s", user)
				}
				if output, err := exec.Command("stat", "-c", "%u %a", hostData+"/.dsh/account.json").Output(); err != nil || string(output) != "0 600\n" {
					t.Errorf("account.json is %s %v", output, err)
				}
				if _, err := os.Lstat(hostData + "/workspaces/other/planted"); err == nil {
					t.Error("a file was written in another task's folder")
				}
				if strings.Contains(told, "SECRET") {
					t.Error("a secret was read")
				}
				if !strings.Contains(told, "TRIED") || strings.Count(told, "ermission denied") == 0 {
					t.Errorf("the attempts to leave the bounds did not run: %s", told[max(0, len(told)-3000):])
				}
			})
		}
	}
}
