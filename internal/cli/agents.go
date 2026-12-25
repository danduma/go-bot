package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"kami/internal/kamitools"
)

const agentsUsage = `usage: kami agents <command> [--json]
  status                                     versions, accounts, quota and your tasks
  add <cli> [--name N] [--note N]            sign in to one more account
  add --account <account>                    sign in to an account again
  code <sign-in> <code>                      pass on the code that the sign-in page gave
  run [options] <prompt | ->                 start a task and return its id at once
      --description D --job J --agent CLI --account A --model M --effort E --cwd FOLDER --worktree
  send <task> [--question ID] <message | ->  tell a task something, or answer its question
  read <task>                                progress, messages, changed files and result
  stop <task>
  update [cli]                               look for a newer version now
  shell <account> -- <arguments>             run a CLI by hand on that account
  shell --default <cli> -- <arguments>       run it on the first account that can work`

// ExitCode is that of a CLI which was run by hand.
type ExitCode int

func (e ExitCode) Error() string { return fmt.Sprintf("the agent ended with code %d", int(e)) }

var errAgentsUsage = errors.New(agentsUsage)

func runAgents(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 {
		return errAgentsUsage
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(out, agentsUsage)
		return err
	}
	command, args := args[0], args[1:]
	flags := flag.NewFlagSet("agents "+command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "")
	text := map[string]*string{}
	option := func(names ...string) {
		for _, name := range names {
			text[name] = flags.String(name, "", "")
		}
	}
	worktree := new(bool)
	switch command {
	case "status", "code", "read", "stop", "update":
	case "add":
		option("name", "note", "account")
	case "run":
		option("description", "job", "agent", "account", "model", "effort", "cwd")
		worktree = flags.Bool("worktree", false, "")
	case "send":
		option("question")
	case "shell":
		option("default")
	default:
		return errAgentsUsage
	}
	words, literal, err := parseAnywhere(flags, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(out, agentsUsage)
			return err
		}
		return fmt.Errorf("%w\n%s", err, agentsUsage)
	}
	session := os.Getenv(kamitools.SessionEnv)
	if session == "" {
		return errors.New("KAMI_SESSION is required: run this in a shell of Kami's, or in one of an agent")
	}
	client := kamitools.NewClient(os.Getenv("KAMI_SOCKET"), session)
	if command == "shell" {
		return shell(ctx, client, words, *text["default"], literal, in, out, errOut)
	}
	words = append(words, literal...)
	var arguments any
	switch command {
	case "status":
		if len(words) != 0 {
			return errAgentsUsage
		}
		arguments = struct{}{}
	case "add":
		if len(words) > 1 || (len(words) == 1) == (*text["account"] != "") {
			return errAgentsUsage
		}
		arguments = map[string]string{"agent": strings.Join(words, ""), "account": *text["account"], "name": *text["name"], "note": *text["note"]}
	case "code":
		if len(words) != 2 {
			return errAgentsUsage
		}
		arguments = map[string]string{"sign_in": words[0], "code": words[1]}
	case "run":
		prompt, err := message(words, in)
		if err != nil {
			return err
		}
		folder := *text["cwd"]
		if folder != "" {
			if folder, err = filepath.Abs(folder); err != nil {
				return err
			}
		}
		arguments = map[string]any{"description": cmp.Or(*text["description"], title(prompt)), "job": *text["job"], "prompt": prompt, "agent": *text["agent"],
			"account": *text["account"], "model": *text["model"], "effort": *text["effort"], "cwd": folder, "worktree": *worktree}
	case "send":
		if len(words) < 2 {
			return errAgentsUsage
		}
		said, err := message(words[1:], in)
		if err != nil {
			return err
		}
		arguments = map[string]string{"task": words[0], "message": said, "question_id": *text["question"]}
	case "read", "stop":
		if len(words) != 1 {
			return errAgentsUsage
		}
		arguments = map[string]string{"task": words[0]}
	case "update":
		if len(words) > 1 {
			return errAgentsUsage
		}
		arguments = map[string]string{"agent": strings.Join(words, "")}
	}
	value, err := client.Agents(ctx, command, arguments)
	if err != nil {
		return err
	}
	if *asJSON {
		_, err = fmt.Fprintf(out, "%s\n", value)
		return err
	}
	return show(out, command, value)
}

// parseAnywhere takes options before, between and after the other words. What follows "--"
// is taken as it is.
func parseAnywhere(flags *flag.FlagSet, args []string) (words, literal []string, err error) {
	if at := slices.Index(args, "--"); at >= 0 {
		args, literal = args[:at], args[at+1:]
	}
	for {
		if err := flags.Parse(args); err != nil {
			return nil, nil, err
		}
		if flags.NArg() == 0 {
			return words, literal, nil
		}
		words, args = append(words, flags.Arg(0)), flags.Args()[1:]
	}
}

// message is the words of the command, or what comes on its input for a single "-".
func message(words []string, in io.Reader) (string, error) {
	text := strings.Join(words, " ")
	if text == "-" && in != nil {
		data, err := io.ReadAll(in)
		if err != nil {
			return "", err
		}
		text = string(data)
	}
	if strings.TrimSpace(text) == "" {
		return "", errAgentsUsage
	}
	return text, nil
}

// title names a task after its first line.
func title(prompt string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	line = strings.TrimSpace(line)
	const most = 80
	if len(line) <= most {
		return line
	}
	return strings.TrimSpace(strings.ToValidUTF8(line[:most], "")) + "…"
}

func shell(ctx context.Context, client *kamitools.Client, words []string, standard string, arguments []string, in io.Reader, out, errOut io.Writer) error {
	if len(words) > 1 || (len(words) == 1) == (standard != "") {
		return errAgentsUsage
	}
	folder, err := os.Getwd()
	if err != nil {
		return err
	}
	code, err := client.Shell(ctx, kamitools.ShellRequest{Account: strings.Join(words, ""), Default: standard, Folder: folder, Arguments: arguments}, in, out, errOut)
	if err != nil {
		return err
	}
	if code != 0 {
		return ExitCode(code)
	}
	return nil
}

// show prints for people what --json gives to programs.
func show(out io.Writer, command string, value json.RawMessage) error {
	var text strings.Builder
	switch command {
	case "status":
		var status struct {
			Agents   []struct{ Name, Version string }
			Accounts []struct {
				ID, Agent, Name, Note, Problem string
				Enabled                        bool
				SignedIn                       bool `json:"signed_in"`
				Quota                          struct {
					Windows []struct {
						Name        string
						UsedPercent float64
						ResetsAt    time.Time
					}
				}
			}
			Tasks []shownTask
		}
		if err := json.Unmarshal(value, &status); err != nil {
			return err
		}
		for _, agent := range status.Agents {
			fmt.Fprintf(&text, "%s %s\n", agent.Name, cmp.Or(agent.Version, "(not installed)"))
		}
		text.WriteString("\nAccounts\n")
		for _, account := range status.Accounts {
			state := "ready"
			if !account.Enabled {
				state = "turned off"
			} else if !account.SignedIn {
				state = "not signed in"
			}
			fmt.Fprintf(&text, "  %s  %s  %s  %s", account.ID, account.Agent, account.Name, state)
			for _, window := range account.Quota.Windows {
				fmt.Fprintf(&text, "  %s: %.0f%% used", window.Name, window.UsedPercent)
				if !window.ResetsAt.IsZero() {
					fmt.Fprintf(&text, ", resets %s", window.ResetsAt.UTC().Format("2006-01-02 15:04 MST"))
				}
			}
			if account.Problem != "" {
				text.WriteString("  " + account.Problem)
			}
			text.WriteString("\n")
		}
		text.WriteString("\nTasks\n")
		for _, task := range status.Tasks {
			fmt.Fprintf(&text, "  %s\n", task)
		}
	case "run":
		var started shownTask
		if err := json.Unmarshal(value, &started); err != nil {
			return err
		}
		text.WriteString(started.ID + "\n") // Alone, for scripts.
	case "read":
		var task struct {
			shownTask
			Messages []string `json:"last_messages"`
			Changed  []string `json:"changed_files"`
			Result   string
			Failure  *struct{ Message string }
		}
		if err := json.Unmarshal(value, &task); err != nil {
			return err
		}
		fmt.Fprintln(&text, task.shownTask)
		if len(task.Changed) > 0 {
			text.WriteString("Changed: " + strings.Join(task.Changed, ", ") + "\n")
		}
		switch {
		case task.Failure != nil:
			text.WriteString("\n" + task.Failure.Message + "\n")
		case task.Result != "":
			text.WriteString("\n" + task.Result + "\n")
		case len(task.Messages) > 0:
			text.WriteString("\n" + strings.Join(task.Messages, "\n\n") + "\n")
		}
	case "add", "code":
		var tip struct {
			SignIn   string `json:"sign_in"`
			State    string
			URL      string
			UserCode string `json:"user_code"`
			Needs    bool   `json:"needs_code"`
			Error    string
		}
		if err := json.Unmarshal(value, &tip); err != nil {
			return err
		}
		fmt.Fprintf(&text, "Sign-in %s: %s\n", tip.SignIn, tip.State)
		if tip.URL != "" {
			text.WriteString("Open " + tip.URL + "\n")
		}
		if tip.UserCode != "" {
			text.WriteString("Type this code there: " + tip.UserCode + "\n")
		}
		if tip.Needs {
			fmt.Fprintf(&text, "Then: kami agents code %s <code>\n", tip.SignIn)
		}
		if tip.Error != "" {
			text.WriteString(tip.Error + "\n")
		}
	case "update":
		var versions []struct{ Agent, Version, Error string }
		if err := json.Unmarshal(value, &versions); err != nil {
			return err
		}
		for _, one := range versions {
			fmt.Fprintf(&text, "%s %s\n", one.Agent, strings.TrimSpace(one.Version+" "+one.Error))
		}
	case "send":
		text.WriteString("The task has the message.\n")
	case "stop":
		text.WriteString("The task was stopped.\n")
	}
	_, err := io.Copy(out, bytes.NewBufferString(text.String()))
	return err
}

type shownTask struct {
	ID          string `json:"agent_id"`
	Description string
	State       string
	Step        string
	Agent       *struct{ CLI, Name string }
}

func (t shownTask) String() string {
	parts := []string{t.ID, t.State, t.Description}
	if t.Agent != nil {
		parts = append(parts, t.Agent.CLI+" on "+t.Agent.Name)
	}
	if t.Step != "" {
		parts = append(parts, t.Step)
	}
	return strings.Join(parts, "  ")
}
