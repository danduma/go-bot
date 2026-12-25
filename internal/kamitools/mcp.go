package kamitools

import (
	"context"
	"encoding/json"
	"io"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ServeMCP uses the SDK for protocol framing and cancellation. List and call are
// forwarded afresh so a long-lived CLI sees current scope and survives restarts.
func ServeMCP(ctx context.Context, client *Client, in io.ReadCloser, out io.WriteCloser) error {
	server := sdk.NewServer(&sdk.Implementation{Name: "kami", Version: "1"}, &sdk.ServerOptions{
		Capabilities: &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}},
	})
	server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, request sdk.Request) (sdk.Result, error) {
			switch method {
			case "tools/list":
				specs, err := client.List(ctx)
				if err != nil {
					return nil, err
				}
				result := &sdk.ListToolsResult{Tools: make([]*sdk.Tool, 0, len(specs))}
				for _, spec := range specs {
					var schema any
					if len(spec.Parameters) == 0 {
						schema = map[string]any{"type": "object"}
					} else if err := json.Unmarshal(spec.Parameters, &schema); err != nil {
						return nil, err
					}
					result.Tools = append(result.Tools, &sdk.Tool{Name: spec.Name, Description: spec.Description, InputSchema: schema})
				}
				return result, nil
			case "tools/call":
				params := request.GetParams().(*sdk.CallToolParamsRaw)
				result, err := client.Call(ctx, params.Name, params.Arguments)
				if err != nil {
					return nil, err
				}
				return &sdk.CallToolResult{IsError: result.IsError, Content: []sdk.Content{&sdk.TextContent{Text: result.Text}}}, nil
			}
			return next(ctx, method, request)
		}
	})
	return server.Run(ctx, &sdk.IOTransport{Reader: in, Writer: out})
}
