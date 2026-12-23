// Package cli routes the standalone kami command to feature clients.
// It does not load Host configuration or start backend services.
package cli

import (
	"context"
	"fmt"
	"io"
	teamcli "kami/internal/team/cli"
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
	fmt.Fprintln(out, "usage: kami <command> [options]\n\nCommands:\n  team    Communicate with your Team and read collaboration skills\n\nUse kami team --help for Team commands.")
}
