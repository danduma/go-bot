package cli

import (
	"embed"
	"flag"
	"fmt"
	"io"
)

// These Team-owned instructions are independent of the execution engine's own
// skill catalog. Fetching them never connects to an engine or the Team service.
//
//go:embed skills/team-collaboration/SKILL.md skills/team-collaboration/references/*.md
var collaborationSkill embed.FS

func runSkills(args []string, stdout, stderr io.Writer) int {
	usage := func(out io.Writer) {
		fmt.Fprintln(out, "usage: go-bot team skills get team-collaboration [--reference coordinator|member|messaging|questions|inbox|public|troubleshooting]")
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		usage(stdout)
		return 0
	}
	if len(args) < 2 || args[0] != "get" || args[1] != "team-collaboration" {
		usage(stderr)
		return 2
	}
	f := flag.NewFlagSet("team skills get team-collaboration", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() {}
	reference := f.String("reference", "", "read a skill reference by name")
	if err := f.Parse(args[2:]); err != nil {
		if err == flag.ErrHelp {
			usage(stdout)
			return 0
		}
		return 2
	}
	if f.NArg() != 0 {
		usage(stderr)
		return 2
	}
	path := "skills/team-collaboration/SKILL.md"
	if *reference != "" {
		// Only bundled references are readable; names are never filesystem paths.
		switch *reference {
		case "coordinator", "member", "messaging", "questions", "inbox", "public", "troubleshooting":
			path = "skills/team-collaboration/references/" + *reference + ".md"
		default:
			fmt.Fprintln(stderr, "Unknown Team skill reference. Read go-bot team skills get team-collaboration for the available references.")
			return 2
		}
	}
	data, err := collaborationSkill.ReadFile(path)
	if err != nil {
		fmt.Fprintln(stderr, "Team collaboration skill is unavailable in this executable.")
		return 1
	}
	if _, err = stdout.Write(data); err != nil {
		fmt.Fprintln(stderr, "Could not write Team skill.")
		return 1
	}
	return 0
}

func teamUsage(out io.Writer) {
	fmt.Fprintln(out, "usage: go-bot team members|send|ask|reply|check|inbox|post [options]")
	fmt.Fprintln(out, "Sender: GO_BOT_ID; optional --socket overrides the default local Host address.")
	fmt.Fprintln(out, "Read the collaboration skill: go-bot team skills get team-collaboration")
}

func isTeamCommand(command string) bool {
	switch command {
	case "members", "send", "ask", "reply", "check", "inbox", "post":
		return true
	default:
		return false
	}
}
