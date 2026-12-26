// Package accounts speaks to the services where a person keeps mail, files,
// tasks and code. It signs requests, renews OAuth tokens and lists what an
// account contains. Storage and policy belong to its callers.
package accounts

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Client makes requests as one connected account.
type Client struct {
	Service Service
	Values  map[string]string
	// Token returns the OAuth access token. renew asks for one that differs
	// from the token the service has just refused.
	Token func(ctx context.Context, refused string) (string, error)
	// Transport is replaced in tests.
	Transport http.RoundTripper
	// Wait overrides the pause between attempts in tests.
	Wait func(context.Context, time.Duration) error
	// TLS is how mail servers are checked. Tests trust their own server with it.
	TLS *tls.Config

	mail *mailSession
}

// Close ends the connection that a listing of mail keeps for reading its messages.
// Call it when the last Fetch has returned.
func (c *Client) Close() {
	if c.mail != nil {
		c.mail.close()
		c.mail = nil
	}
}

type Request struct {
	Method, URL string
	Query       url.Values
	Header      http.Header
	Body        []byte
	// Limit bounds the response. Zero means 16 MiB.
	Limit int64
}

type Response struct {
	Status    int
	Header    http.Header
	Body      []byte
	Truncated bool
}

// Error is an answer that refuses a request.
type Error struct {
	Service string
	Status  int
	Detail  string
}

func (e *Error) Error() string {
	text := fmt.Sprintf("%s answered %d", e.Service, e.Status)
	switch e.Status {
	case 401:
		text = e.Service + " does not accept this sign-in"
	case 403:
		text = e.Service + " does not permit this"
	case 429:
		text = e.Service + " asks to slow down"
	}
	if e.Detail != "" {
		text += ": " + e.Detail
	}
	return text
}

// ErrHost refuses to send the account's credentials to another service.
var ErrHost = errors.New("this address does not belong to the connected service")

// Hosts lists the addresses this account's credentials may be sent to.
func (c *Client) Hosts() []string {
	hosts := []string{}
	for _, host := range c.Service.Hosts {
		if strings.Contains(host, "{site}") {
			host = strings.ReplaceAll(host, "{site}", c.Values["site"])
		}
		if host != "" {
			hosts = append(hosts, host)
		}
	}
	return hosts
}

func (c *Client) allowed(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return false
	}
	for _, host := range c.Hosts() {
		if strings.EqualFold(u.Hostname(), host) {
			return true
		}
	}
	return false
}

// Allowed reports whether an address belongs to the connected service.
func (c *Client) Allowed(address string) bool {
	u, err := url.Parse(address)
	return err == nil && c.allowed(u)
}

// Do sends one request. A service's refusal is a Response, not an error.
func (c *Client) Do(ctx context.Context, in Request) (Response, error) {
	u, err := url.Parse(in.URL)
	if err != nil || !c.allowed(u) {
		return Response{}, ErrHost
	}
	refused := ""
	for {
		out, token, err := c.send(ctx, *u, in, refused)
		if err == nil && out.Status == 401 && token != "" && refused == "" {
			refused = token
			continue
		}
		return out, err
	}
}

func (c *Client) send(ctx context.Context, u url.URL, in Request, refused string) (Response, string, error) {
	query := u.Query()
	for key, values := range in.Query {
		query[key] = values
	}
	header := http.Header{"Accept": {"application/json"}, "User-Agent": {"Kami"}}
	if len(in.Body) > 0 {
		header.Set("Content-Type", "application/json")
	}
	for key, value := range c.Service.Header {
		header.Set(key, value)
	}
	for key, values := range in.Header {
		header[http.CanonicalHeaderKey(key)] = values
	}
	token := ""
	if c.Service.OAuth != nil {
		var err error
		if token, err = c.Token(ctx, refused); err != nil {
			return Response{}, "", err
		}
	}
	secret := http.Header{}
	c.Service.sign(c.Values, token, secret)
	for key, values := range secret {
		header[key] = values
	}
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, in.Method, u.String(), bytes.NewReader(in.Body))
	if err != nil {
		return Response{}, "", err
	}
	req.Header = header
	client := http.Client{Transport: c.Transport, Timeout: 2 * time.Minute, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 5 || next.URL.Scheme != "https" {
			return errors.New("unexpected redirect")
		}
		// Downloads continue on storage hosts, which get no credentials.
		if !c.allowed(next.URL) {
			for key := range secret {
				next.Header.Del(key)
			}
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		// The address in a transport error may contain a key.
		var failed *url.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		return Response{}, "", fmt.Errorf("reach %s: %w", c.Service.Name, err)
	}
	defer res.Body.Close()
	limit := in.Limit
	if limit == 0 {
		limit = 16 << 20
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return Response{}, "", fmt.Errorf("read the answer of %s: %w", c.Service.Name, err)
	}
	out := Response{Status: res.StatusCode, Header: res.Header, Body: body}
	if int64(len(body)) > limit {
		out.Body, out.Truncated = body[:limit], true
	}
	return out, token, nil
}

func (c *Client) wait(ctx context.Context, d time.Duration) error {
	if c.Wait != nil {
		return c.Wait(ctx, d)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// raw is Do for the listing code: it waits when asked to and fails on refusal.
func (c *Client) raw(ctx context.Context, in Request) (Response, error) {
	for attempt := 0; ; attempt++ {
		out, err := c.Do(ctx, in)
		if err == nil && out.Status == 403 && limited(out) {
			out.Status = 429 // Callers tell a limit from an item they may not read.
		}
		busy := err == nil && (out.Status == 429 || out.Status >= 500)
		pause := time.Duration(1<<attempt) * time.Second
		attempts := 4
		if err == nil && out.Status == 429 {
			attempts = 6 // 63 seconds in all, because many limits are per minute.
		}
		if busy {
			if seconds, e := strconv.Atoi(out.Header.Get("Retry-After")); e == nil && seconds > 0 {
				pause = time.Duration(min(seconds, 120)) * time.Second
			} else if reset, e := strconv.ParseInt(out.Header.Get("X-Ratelimit-Reset"), 10, 64); e == nil && out.Header.Get("X-Ratelimit-Remaining") == "0" && reset > 1e9 {
				pause = max(time.Until(time.Unix(reset, 0)), time.Second)
				// An hourly limit outlasts this run; the next one continues.
				busy = pause <= 2*time.Minute
			}
		}
		if attempt < attempts && busy {
			if err := c.wait(ctx, pause); err != nil {
				return out, err
			}
			continue
		}
		if err == nil && out.Status >= 300 {
			err = &Error{Service: c.Service.Name, Status: out.Status, Detail: detail(out.Body)}
		}
		return out, err
	}
}

// limited recognizes services that report a rate limit as "forbidden".
func limited(r Response) bool {
	return r.Header.Get("X-Ratelimit-Remaining") == "0" || bytes.Contains(r.Body, []byte("ateLimitExceeded"))
}

var spaces = regexp.MustCompile(`\s+`)

func detail(body []byte) string {
	var value struct {
		Error       any    `json:"error"`
		Message     string `json:"message"`
		Description string `json:"error_description"`
		Summary     string `json:"error_summary"`
	}
	if json.Unmarshal(body, &value) != nil {
		return ""
	}
	text := value.Description
	if text == "" {
		text = value.Message
	}
	if text == "" {
		text = value.Summary
	}
	if text == "" {
		switch e := value.Error.(type) {
		case string:
			text = e
		case map[string]any:
			text, _ = e["message"].(string)
		}
	}
	return clip(strings.TrimSpace(spaces.ReplaceAllString(text, " ")), 300)
}

func (c *Client) get(ctx context.Context, address string, query url.Values, out any) error {
	r, err := c.raw(ctx, Request{Method: "GET", URL: address, Query: query})
	return c.decode(r, err, out)
}

func (c *Client) post(ctx context.Context, address string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	r, err := c.raw(ctx, Request{Method: "POST", URL: address, Body: data})
	return c.decode(r, err, out)
}

func (c *Client) decode(r Response, err error, out any) error {
	if err != nil {
		return err
	}
	if r.Truncated || json.Unmarshal(r.Body, out) != nil {
		return fmt.Errorf("%s sent an answer that cannot be read", c.Service.Name)
	}
	return nil
}

// graphql runs a query. GraphQL reports failures with status 200.
func (c *Client) graphql(ctx context.Context, address, query string, variables map[string]any, out any) error {
	var answer struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := c.post(ctx, address, map[string]any{"query": query, "variables": variables}, &answer); err != nil {
		return err
	}
	if len(answer.Errors) > 0 {
		return &Error{Service: c.Service.Name, Status: 400, Detail: clip(answer.Errors[0].Message, 300)}
	}
	return json.Unmarshal(answer.Data, out)
}

func clip(text string, limit int) string {
	if r := []rune(text); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return text
}
