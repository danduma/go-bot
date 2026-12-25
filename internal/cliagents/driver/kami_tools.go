package driver

import (
	"slices"
	"strings"
	"time"
)

const KamiSocket = "/root/harness/.dsh/agents/socket/kami.sock"
const ToolTimeout = 10 * time.Minute

// KamiTools uses an argument for identity because Codex filters MCP environments.
// The Host registers the random session with its scoped resolver before use.
func KamiTools(session, socket string) ToolServer {
	if socket == "" {
		socket = KamiSocket
	}
	return ToolServer{Command: "kami", Arguments: []string{"mcp", "--session", session},
		Variables: []string{SessionVariable + "=" + session, "KAMI_SOCKET=" + socket}}
}

// toolEnvironment also gives shell commands the socket used by the MCP server.
// Other entries belong to the MCP subprocess, such as its own HOME.
func toolEnvironment(env Environment, tools ToolServer) Environment {
	env.Variables = slices.Clone(env.Variables)
	for _, entry := range tools.Variables {
		name, _, _ := strings.Cut(entry, "=")
		if name != "KAMI_SOCKET" {
			continue
		}
		env.Variables = slices.DeleteFunc(env.Variables, func(other string) bool { return strings.HasPrefix(other, name+"=") })
		env.Variables = append(env.Variables, entry)
	}
	return env
}
