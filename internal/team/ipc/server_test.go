package ipc

import (
	"bytes"
	"context"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go-bot/enginebridge"
	teamcli "go-bot/internal/team/cli"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/protocol"
	"go-bot/internal/team/service"
	"go-bot/internal/team/store/files"
)

var installedCLI = flag.String("cli-binary", "", "existing standalone CLI binary for container integration")
var installedSocket = flag.String("cli-socket", "", "socket path for container integration")

func TestCLIUsesBotIDAndTrackedUserQuestions(t *testing.T) {
	store, err := files.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	gateway, _ := enginebridge.NewRegistry()
	svc, err := service.New(t.Context(), store, gateway)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	st, err := svc.Create(service.CreateInput{Name: "CLI group"})
	if err != nil {
		t.Fatal(err)
	}
	var cid string
	for id := range st.Conversations {
		cid = id
	}
	caller := service.Caller{TeamID: st.Team.ID, ConversationID: cid, ActorID: domain.CoordinatorID, BindingID: "binding", Epoch: 1}
	_, err = store.Update(st.Team.ID, func(st *domain.State) error {
		st.Bindings[caller.BindingID] = domain.Binding{ID: caller.BindingID, BotID: caller.ActorID, ConversationID: cid, Epoch: 1}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "team-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := *installedSocket
	if socket == "" {
		socket = filepath.Join(dir, "team.sock")
	}
	server, err := NewServer(t.Context(), socket)
	if err != nil {
		t.Fatal(err)
	}
	server.Service = svc
	server.Start()
	defer server.Close()
	var routing []string
	if socket != protocol.DefaultSocket {
		routing = []string{"--socket", socket}
	}
	botID := "coordinator:" + st.Team.ID
	executable := *installedCLI
	if executable == "" {
		executable = filepath.Join(t.TempDir(), "go-bot")
		build := exec.CommandContext(t.Context(), "go", "build", "-o", executable, "./cmd/go-bot")
		build.Dir = filepath.Join("..", "..", "..")
		if output, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build standalone CLI: %v\n%s", err, output)
		}
	}
	info, err := os.Lstat(executable)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatal("CLI must be its own executable", err)
	}
	var out, stderr bytes.Buffer
	if code := runCLI(t.Context(), executable, append([]string{"team", "ask", "--to", "user", "--question", "Choose platform", "--options", "Web,Mobile", "--json"}, routing...), botID, &out, &stderr); code != 0 {
		t.Fatal(code, stderr.String())
	}
	if !strings.Contains(out.String(), `"state":"pending"`) {
		t.Fatal(out.String())
	}
	current, _, _ := svc.Read(st.Team.ID)
	if len(current.Questions) != 1 {
		t.Fatal("CLI did not persist the question")
	}
	var questionID string
	for id := range current.Questions {
		questionID = id
	}
	if err = svc.AnswerQuestion(st.Team.ID, questionID, "Web"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	stderr.Reset()
	if code := runCLI(t.Context(), executable, append([]string{"team", "ask", "--resume", questionID, "--timeout-ms", "100", "--json"}, routing...), botID, &out, &stderr); code != 0 || !strings.Contains(out.String(), `"state":"answered"`) {
		t.Fatal(code, out.String(), stderr.String())
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	response, err := teamcli.ClientCall(ctx, socket, protocol.Request{Version: 1, BotID: "missing", Command: "members"})
	if err != nil || response.Error == nil || response.Error.Code != "invalid_input" {
		t.Fatal(response, err)
	}
	_, err = store.Update(st.Team.ID, func(st *domain.State) error {
		b := st.Bindings[caller.BindingID]
		b.Epoch++
		st.Bindings[b.ID] = b
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	stderr.Reset()
	if code := runCLI(t.Context(), executable, append([]string{"team", "members", "--json"}, routing...), botID, &out, &stderr); code != 0 {
		t.Fatal("Bot ID did not resolve the current binding", stderr.String())
	}

}

func runCLI(ctx context.Context, executable string, args []string, botID string, out, stderr *bytes.Buffer) int {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = []string{protocol.BotIDEnvironment + "=" + botID}
	cmd.Stdout = out
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode()
		}
		return -1
	}
	return 0
}
