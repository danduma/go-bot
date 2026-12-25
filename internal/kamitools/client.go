package kamitools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"

	"kami/harness/agent"
)

type Client struct {
	http    *http.Client
	dial    func(context.Context) (net.Conn, error)
	session string
}

func NewClient(socket, session string) *Client {
	if socket == "" {
		socket = DefaultSocket
	}
	dial := func(ctx context.Context) (net.Conn, error) { return (&net.Dialer{}).DialContext(ctx, "unix", socket) }
	return &Client{session: session, dial: dial, http: &http.Client{Timeout: ToolTimeout, Transport: &http.Transport{
		// Each operation reconnects; never retry a call that may have had effects.
		DisableKeepAlives: true,
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
	}}}
}

func (c *Client) List(ctx context.Context) ([]agent.ToolSpec, error) {
	var specs []agent.ToolSpec
	err := c.request(ctx, http.MethodGet, "/tools", nil, &specs)
	return specs, err
}
func (c *Client) Call(ctx context.Context, name string, args json.RawMessage) (Result, error) {
	var result Result
	data, err := json.Marshal(Call{Name: name, Arguments: args})
	if err != nil {
		return result, err
	}
	err = c.request(ctx, http.MethodPost, "/tools/call", data, &result)
	return result, err
}
func (c *Client) request(ctx context.Context, method, path string, data []byte, out any) error {
	request, err := http.NewRequestWithContext(ctx, method, "http://kami"+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set(SessionHeader, c.session)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("Kami tools: %s: %s", response.Status, string(body))
	}
	return json.NewDecoder(response.Body).Decode(out)
}
