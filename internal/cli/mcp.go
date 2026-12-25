// Package cli implements the Kami command available inside CLI workers.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	kamiskill "kami/internal/cli/skills/kami"
	"kami/internal/kamitools"
)

// Run keeps stdout for machine output, especially the MCP JSON lines protocol.
func Run(ctx context.Context, args []string, in io.ReadCloser, out io.Writer, errOut io.Writer) error {
	if len(args) == 3 && args[0] == "skills" && args[1] == "get" && args[2] == "kami" {
		_, err := io.WriteString(out, kamiskill.Content())
		return err
	}
	if len(args) > 0 && args[0] == "mcp" {
		flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
		flags.SetOutput(errOut)
		session := flags.String("session", os.Getenv(kamitools.SessionEnv), "worker session")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("usage: kami mcp --session <session>")
		}
		if *session == "" {
			return errors.New("worker session required: --session or KAMI_SESSION")
		}
		return kamitools.ServeMCP(ctx, kamitools.NewClient(os.Getenv("KAMI_SOCKET"), *session), in, writeCloser{out})
	}
	if len(args) > 0 && args[0] == "agents" {
		return runAgents(ctx, args[1:], in, out, errOut)
	}
	if len(args) >= 2 && args[0] == "tools" {
		session := os.Getenv(kamitools.SessionEnv)
		if session == "" {
			return errors.New("KAMI_SESSION is required")
		}
		client := kamitools.NewClient(os.Getenv("KAMI_SOCKET"), session)
		if len(args) == 2 && args[1] == "list" {
			list, err := client.List(ctx)
			if err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(list)
		}
		if len(args) == 5 && args[1] == "call" && args[3] == "--json" {
			raw := json.RawMessage(args[4])
			var object map[string]json.RawMessage
			if err := json.Unmarshal(raw, &object); err != nil || object == nil {
				return errors.New("--json requires a JSON object")
			}
			result, err := client.Call(ctx, args[2], raw)
			if err != nil {
				return err
			}
			if err := json.NewEncoder(out).Encode(result); err != nil {
				return err
			}
			if result.IsError {
				return fmt.Errorf("tool %s failed", args[2])
			}
			return nil
		}
	}
	return errors.New("usage: kami mcp --session <session> | tools list | tools call <name> --json '<object>' | agents <command> | skills get kami")
}

// The caller owns its output stream.
type writeCloser struct{ io.Writer }

func (writeCloser) Close() error { return nil }
