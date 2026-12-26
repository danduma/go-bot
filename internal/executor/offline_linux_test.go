//go:build linux

package executor

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// An offline program can use the Host's socket and nothing of the network, while the same
// program without that limit can use both.
func TestAnOfflineProgramHasOnlyUnixSockets(t *testing.T) {
	b := newBounds(t)
	folder := filepath.Join(b.root, ".dsh", privateSocket)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	unixSocket, err := net.Listen("unix", folder+"/jobs.sock")
	if err != nil {
		t.Fatal(err)
	}
	// Landlock closes the ports that the system chooses to every such program, so this
	// one is outside that range.
	tcp, err := net.Listen("tcp", "127.0.0.1:18473")
	if err != nil {
		t.Fatal(err)
	}
	for _, listener := range []net.Listener{unixSocket, tcp} {
		t.Cleanup(func() { _ = listener.Close() })
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()
	}
	python := func(code string) string { return `python3 -c 'from socket import *; ` + code + `'` }
	network := []string{
		python(`create_connection(("127.0.0.1", 18473), 5)`),
		python(`socket(AF_INET, SOCK_DGRAM).sendto(b"a", ("127.0.0.1", 18473))`),
		python(`socket(AF_INET6, SOCK_STREAM)`),
		python(`socket(AF_INET6, SOCK_DGRAM)`),
		python(`socket(AF_INET, SOCK_STREAM).bind(("127.0.0.1", 18474))`),
		python(`socket(AF_NETLINK, SOCK_RAW, 0)`),
		`sh -c "` + `python3 -c 'import socket; socket.socket()'` + `"`, // Started by what it started.
	}
	local := []string{
		python(`socket(AF_UNIX).connect("` + folder + `/jobs.sock")`),
		python(`a, b = socketpair(); a.send(b"a"); assert b.recv(1) == b"a"`),
		"echo a > file && cat file",
	}
	access := b.channel()
	access.Connect = []string{folder}
	b.allowed(access, append(network, local...)...)
	access.Offline = true
	b.refused(access, network...)
	b.allowed(access, local...)
}
