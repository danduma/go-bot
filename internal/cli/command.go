// Package cli routes the standalone go-bot command to feature clients.
// It does not load Host configuration or start backend services.
package cli

import (
	"context"
	"fmt"
	teamcli "go-bot/internal/team/cli"
	"io"
)

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "--help", "-h":
		usage(stdout)
		return 0
	case "team":
		return teamcli.Run(ctx, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		usage(stderr)
		return 2
	}
}
func usage(out io.Writer) {
	fmt.Fprintln(out, "usage: go-bot <command> [options]\n\nCommands:\n  team    Communicate with your Team and read collaboration skills\n\nUse go-bot team --help for Team commands.")
}
