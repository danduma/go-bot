package apps

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"kami/internal/approvals"
)

var ErrFetchAddress = errors.New("app_fetch_address_refused")
var ErrFetchApprovalUnavailable = errors.New("app_fetch_approval_unavailable")

// FetchManifest is the networking part of kami.json. Market provenance is
// installation metadata held by the Host, never a field in this file.
type FetchManifest struct {
	Network []string `json:"network"`
}

type FetchApp struct {
	Market    bool
	Addresses []string // What kami.json lists, for an app from the market.
	// GrantedOrigins are more origins that the owner allows such an app. Only these may
	// be in the home network.
	GrantedOrigins []string
	Origin         approvals.Origin
}

type FetchKey struct {
	Address string // Exact HTTP(S) origin to which this key belongs.
	Header  string
	Value   string
}

type FetchOptions struct {
	App               func(context.Context, string) (FetchApp, error)
	Key               func(context.Context, string, string) (FetchKey, error)
	ChangesAllowed    func(context.Context, string, string) (bool, error)
	HostIPs           []netip.Addr
	ContainerNetworks []netip.Prefix
	Approvals         *approvals.Service
}

type FetchRequest struct {
	URL     string      `json:"url"`
	Method  string      `json:"method,omitempty"`
	Headers http.Header `json:"headers,omitempty"`
	Body    []byte      `json:"body,omitempty"`
	Key     string      `json:"key,omitempty"`
}

type FetchResult struct {
	URL      string             `json:"url,omitempty"`
	Status   int                `json:"status,omitempty"`
	Headers  http.Header        `json:"headers,omitempty"`
	Body     []byte             `json:"body,omitempty"`
	Pending  bool               `json:"pending,omitempty"`
	Approval *approvals.Request `json:"approval,omitempty"`
}

type FetchService struct {
	options     FetchOptions
	hostIPs     []netip.Addr
	lookupIP    func(context.Context, string) ([]netip.Addr, error)
	dialContext func(context.Context, string, string) (net.Conn, error)
}

// NewFetchService is configured once during Host startup. ContainerNetworks
// must describe the deployment's container networks, rather than all private
// ranges: the owner's home devices are legitimate destinations.
func NewFetchService(options FetchOptions) *FetchService {
	s := &FetchService{options: options,
		dialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext}
	// Adapt the resolver's network argument without adding another DNS lookup.
	s.lookupIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
	addresses, _ := net.InterfaceAddrs()
	for _, address := range addresses {
		if prefix, err := netip.ParsePrefix(address.String()); err == nil {
			s.hostIPs = append(s.hostIPs, prefix.Addr().Unmap())
		}
	}
	if options.Approvals != nil {
		s.UseApprovals(options.Approvals)
	}
	return s
}

func fetchURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, ErrInvalid
	}
	u.Fragment = ""
	return u, nil
}

func fetchOrigin(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host
}

func (s *FetchService) prepare(ctx context.Context, id string, in FetchRequest) (FetchApp, *url.URL, FetchKey, error) {
	var app FetchApp
	var key FetchKey
	if s.options.App == nil {
		return app, nil, key, ErrNotFound
	}
	app, err := s.options.App(ctx, id)
	if err != nil {
		return app, nil, key, err
	}
	u, err := fetchURL(in.URL)
	if err == nil {
		_, err = s.checkURL(app, u)
	}
	if err != nil {
		return app, nil, key, err
	}
	if in.Key != "" {
		if s.options.Key == nil {
			return app, nil, key, ErrNotFound
		}
		key, err = s.options.Key(ctx, id, in.Key)
		if err != nil {
			return app, nil, key, err
		}
		address, err := fetchURL(key.Address)
		if err != nil || fetchOrigin(address) != fetchOrigin(u) {
			return app, nil, key, ErrFetchAddress
		}
		if key.Header == "" || strings.EqualFold(key.Header, "Host") {
			return app, nil, key, ErrInvalid
		}
	}
	return app, u, key, nil
}

// Fetch is shared by page requests and app jobs. The app ID and its Origin are
// selected by the Host. There is deliberately no caller-supplied approval flag.
func (s *FetchService) Fetch(ctx context.Context, id string, in FetchRequest) (FetchResult, error) {
	if in.Method == "" {
		in.Method = http.MethodGet
	}
	app, u, key, err := s.prepare(ctx, id, in)
	if err != nil {
		return FetchResult{}, err
	}
	if in.Key != "" && in.Method != http.MethodGet && in.Method != http.MethodHead {
		allowed := false
		if s.options.ChangesAllowed != nil {
			allowed, err = s.options.ChangesAllowed(ctx, id, fetchOrigin(u))
			if err != nil {
				return FetchResult{}, err
			}
		}
		if !allowed {
			return s.requestApproval(id, app, in, key.Header)
		}
	}
	answer, err := s.execute(ctx, id, in)
	return answer.FetchResult, err
}

// fetchAnswer adds what an approval needs to tell what became of a change. None
// of it goes to the app.
type fetchAnswer struct {
	FetchResult
	connected bool   // False: no connection was made, so nothing was sent.
	replaced  bool   // A redirect turned the change into a plain read.
	secret    string // The stored key that was sent.
}

// fetchHeaders gives the page's headers as they are sent. JSON object keys need
// not use HTTP's canonical casing, so differently cased copies are merged before
// credentials are replaced or stripped. Host always follows the URL.
func fetchHeaders(in http.Header) http.Header {
	headers := make(http.Header)
	for name, values := range in {
		for _, value := range values {
			headers.Add(name, value)
		}
	}
	headers.Del("Host")
	return headers
}

func (s *FetchService) execute(ctx context.Context, id string, in FetchRequest) (answer fetchAnswer, err error) {
	app, u, key, err := s.prepare(ctx, id, in)
	if err != nil {
		return answer, errors.Join(approvals.ErrNotMade, err)
	}
	// This is a real I/O timeout, independent of the simulated product clock.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var connected atomic.Bool
	defer func() { answer.connected = connected.Load() }()
	// For the address of the current hop. It is only set between two requests, when no
	// connection is being made.
	allowPrivate := false
	dial := func(ctx context.Context, network, target string) (net.Conn, error) {
		conn, err := s.dial(ctx, app, allowPrivate, network, target)
		if err == nil {
			connected.Store(true)
		}
		return conn, err
	}
	transport := &http.Transport{DialContext: dial, DisableKeepAlives: true, TLSHandshakeTimeout: 10 * time.Second}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	headers := fetchHeaders(in.Headers)
	if in.Key != "" {
		headers.Set(key.Header, key.Value)
		answer.secret = key.Value
	}
	method, body := in.Method, in.Body
	if method == "" {
		method = http.MethodGet
	}
	for redirects := 0; ; redirects++ {
		if allowPrivate, err = s.checkURL(app, u); err != nil {
			return answer, err
		}
		request, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
		if err != nil {
			return answer, errors.Join(approvals.ErrNotMade, err)
		}
		request.Header = headers.Clone()
		response, err := client.Do(request)
		if err != nil {
			return answer, err
		}
		location := response.Header.Get("Location")
		if location != "" && (response.StatusCode == 301 || response.StatusCode == 302 || response.StatusCode == 303 || response.StatusCode == 307 || response.StatusCode == 308) {
			response.Body.Close()
			if redirects >= 10 {
				return answer, errors.New("app_fetch_too_many_redirects")
			}
			next, err := u.Parse(location)
			if err != nil {
				return answer, ErrInvalid
			}
			next, err = fetchURL(next.String())
			if err != nil {
				return answer, err
			}
			if fetchOrigin(next) != fetchOrigin(u) {
				headers.Del("Authorization")
				headers.Del("Proxy-Authorization")
				headers.Del("Cookie")
				if key.Header != "" {
					headers.Del(key.Header)
				}
			}
			if (response.StatusCode == 301 || response.StatusCode == 302 || response.StatusCode == 303) && method != http.MethodGet && method != http.MethodHead {
				method, body = http.MethodGet, nil
				answer.replaced = true
				headers.Del("Content-Type")
				headers.Del("Content-Length")
			}
			u = next
			continue
		}
		data, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			return answer, err
		}
		answer.FetchResult = FetchResult{URL: u.String(), Status: response.StatusCode, Headers: response.Header, Body: data}
		return answer, nil
	}
}
