package cli

import (
	"context"
	"encoding/json"
	"go-bot/enginebridge"
	"go-bot/internal/team/protocol"
	"io"
	"net"
	"strings"
)

func ClientCall(ctx context.Context, path string, request protocol.Request) (protocol.Response, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return protocol.Response{}, enginebridge.NewError("engine_unavailable", "cannot connect to Team host")
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if err = json.NewEncoder(conn).Encode(request); err != nil {
		return protocol.Response{}, enginebridge.NewError("submission_unconfirmed", "command submission could not be confirmed; inspect inbox before repeating it")
	}
	var response protocol.Response
	if err = json.NewDecoder(io.LimitReader(conn, 2<<20)).Decode(&response); err != nil {
		return protocol.Response{}, enginebridge.NewError("submission_unconfirmed", "command outcome could not be confirmed; do not resend automatically")
	}
	return response, nil
}

func ParseOptions(value string) []string {
	if value == "" {
		return nil
	}
	return strings.Split(value, ",")
}
