package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestKamiToolsSessionAndSocket(t *testing.T) {
	tools := KamiTools("random-session", "/tmp/kami.sock")
	if tools.Command != "kami" || !slices.Equal(tools.Arguments, []string{"mcp", "--session", "random-session"}) {
		t.Fatalf("MCP launch: %+v", tools)
	}
	env := Environment{Variables: []string{"KAMI_SESSION=random-session", "KAMI_SOCKET=old", "KEEP=yes"}}
	env = toolEnvironment(env, tools)
	if env.Variable(SessionVariable) != "random-session" || env.Variable("KAMI_SOCKET") != "/tmp/kami.sock" || env.Variable("KEEP") != "yes" {
		t.Fatalf("worker environment: %v", env.Variables)
	}
	if !slices.Contains(KamiTools("random-session", "").Variables, "KAMI_SOCKET=/root/harness/.dsh/agents/socket/kami.sock") {
		t.Fatal("missing default socket")
	}
}

func TestKamiMCPDriverConfiguration(t *testing.T) {
	tools := KamiTools("random-session", "/tmp/kami.sock")
	options := Options{Tools: tools}
	env := Environment{Tools: t.TempDir(), Files: t.TempDir()}
	if ToolTimeout != 10*time.Minute {
		t.Fatal(ToolTimeout)
	}

	c := &codex{rpcProcess: &rpcProcess{session: &rpcSession{options: options}}}
	args := c.command(&env)
	if !slices.Contains(args, "mcp_servers.kami.tool_timeout_sec=600") || !slices.Contains(args, `mcp_servers.kami.args=["mcp","--session","random-session"]`) {
		t.Fatalf("Codex MCP: %v", args)
	}

	args, err := claudeArguments(options, env, "id", false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "--mcp-config") {
		t.Fatal(args)
	}
	data, err := os.ReadFile(filepath.Join(env.Tools, "claude-tools.json"))
	if err != nil {
		t.Fatal(err)
	}
	var claudeConfig struct {
		Servers map[string]struct {
			Timeout int
			Args    []string
			Env     map[string]string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &claudeConfig); err != nil {
		t.Fatal(err)
	}
	server := claudeConfig.Servers["kami"]
	if server.Timeout != 600000 || !slices.Equal(server.Args, tools.Arguments) || server.Env[SessionVariable] != "random-session" {
		t.Fatalf("Claude MCP: %s", data)
	}

	a := &acp{rpcProcess: &rpcProcess{session: &rpcSession{options: options}}}
	servers := a.servers()
	if len(servers) != 1 || servers[0]["timeoutSeconds"] != 600 {
		t.Fatalf("agy MCP: %+v", servers)
	}

	o := &openCode{rpcProcess: &rpcProcess{session: &rpcSession{options: options}}}
	o.command(&env)
	if o.unready != nil {
		t.Fatal(o.unready)
	}
	var config struct {
		MCP struct {
			Servers map[string]struct {
				Command     []string
				Environment map[string]string
				Timeout     struct{ Execution int }
			}
		}
	}
	raw := env.Variable("OPENCODE_CONFIG_CONTENT")
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatal(err)
	}
	oc := config.MCP.Servers["kami"]
	if oc.Timeout.Execution != 600000 || !slices.Equal(oc.Command, append([]string{"kami"}, tools.Arguments...)) || oc.Environment["KAMI_SOCKET"] != "/tmp/kami.sock" {
		t.Fatal(raw)
	}
}

func TestToolEnvironmentDoesNotChangeSessionIdentity(t *testing.T) {
	original := Environment{Variables: []string{"KAMI_SESSION=owner", "KAMI_SOCKET=old", "HOME=/worker/home"}}
	result := toolEnvironment(original, ToolServer{Variables: []string{"KAMI_SESSION=other", "KAMI_SOCKET=new", "HOME=/mcp/home"}})
	if result.Variable(SessionVariable) != "owner" || result.Variable("KAMI_SOCKET") != "new" || result.Variable("HOME") != "/worker/home" {
		t.Fatal(result.Variables)
	}
	if strings.Join(original.Variables, ",") != "KAMI_SESSION=owner,KAMI_SOCKET=old,HOME=/worker/home" {
		t.Fatal("mutated lease")
	}
}
