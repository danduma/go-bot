package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"go-bot/internal/team/domain"
	"go-bot/internal/team/protocol"
)

// Run executes Team client commands. It never starts or imports the Host.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		teamUsage(stderr)
		return 2
	}
	if args[0] == "skills" {
		return runSkills(args[1:], stdout, stderr)
	}
	if args[0] == "--help" || args[0] == "-h" {
		teamUsage(stdout)
		return 0
	}
	if !isTeamCommand(args[0]) {
		fmt.Fprintln(stderr, "unknown Team command")
		teamUsage(stderr)
		return 2
	}
	f := flag.NewFlagSet("team "+args[0], flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() { teamUsage(stderr); f.PrintDefaults() }
	socket := f.String("socket", protocol.DefaultSocket, "local Host Unix socket")
	to := f.String("to", "", "recipient: coordinator, bot:<id>, or user (ask)")
	text := f.String("text", "", "message text")
	textFile := f.String("text-file", "", "message file")
	question := f.String("question", "", "question text")
	questionFile := f.String("question-file", "", "question file")
	id := f.String("id", "", "message id")
	resume := f.String("resume", "", "question to resume")
	replyTo := f.String("reply-to", "", "public message reference")
	options := f.String("options", "", "comma-separated choices")
	after := f.String("after", "0", "mail sequence")
	limit := f.Int("limit", 30, "page size")
	peek := f.Bool("peek", false, "view without receiving")
	wait := f.Bool("wait", false, "wait for an answer or new mail")
	timeout := f.Int("timeout-ms", 30000, "wait limit, maximum 30000")
	_ = f.Bool("json", false, "JSON output (always used)")
	if err := f.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if f.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected arguments; read go-bot team skills get team-collaboration")
		return 2
	}
	values := []string{*text, *textFile, *question, *questionFile}
	count := 0
	for _, v := range values {
		if v != "" {
			count++
		}
	}
	if count > 1 || (*resume != "" && count > 0) {
		fmt.Fprintln(stderr, "choose one text or question source; resume creates no question")
		return 2
	}
	body := *text
	if *question != "" {
		body = *question
	}
	filename := *textFile
	if *questionFile != "" {
		filename = *questionFile
	}
	if filename != "" {
		r, err := os.Open(filename)
		if err != nil {
			fmt.Fprintln(stderr, "cannot read message file")
			return 2
		}
		data, err := io.ReadAll(io.LimitReader(r, (512<<10)+1))
		r.Close()
		if err != nil || len(data) > 512<<10 {
			fmt.Fprintln(stderr, "message file exceeds limit or cannot be read")
			return 2
		}
		body = string(data)
	}
	seq, err := strconv.ParseUint(*after, 10, 64)
	if err != nil || *timeout < 1 || *timeout > 30000 {
		fmt.Fprintln(stderr, "invalid sequence or timeout")
		return 2
	}
	if *resume != "" {
		if *id != "" {
			fmt.Fprintln(stderr, "choose id or resume")
			return 2
		}
		*id = *resume
		*wait = true
	}
	botID := os.Getenv(protocol.BotIDEnvironment)
	if botID == "" {
		fmt.Fprintln(stderr, "GO_BOT_ID is required for Team commands")
		return 1
	}
	request := protocol.Request{Version: 1, BotID: botID, Command: args[0], To: *to, Text: body, ID: *id, ReplyTo: *replyTo, Options: ParseOptions(*options), After: domain.Sequence(seq), Limit: *limit, Peek: *peek, Wait: *wait, TimeoutMS: *timeout}
	call, cancel := context.WithTimeout(ctx, time.Duration(*timeout)*time.Millisecond+5*time.Second)
	defer cancel()
	response, err := ClientCall(call, *socket, request)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if response.Error != nil {
		_ = json.NewEncoder(stderr).Encode(response)
		return 1
	}
	_ = json.NewEncoder(stdout).Encode(response.Result)
	return 0
}
