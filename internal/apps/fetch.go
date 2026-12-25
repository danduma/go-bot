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
	Addresses []string
	Origin    approvals.Origin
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
		err = s.checkURL(app, u)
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
	app, u, _, err := s.prepare(ctx, id, in)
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
			return s.requestApproval(id, app, in)
		}
	}
	return s.execute(ctx, id, in)
}

func (s *FetchService) execute(ctx context.Context, id string, in FetchRequest) (FetchResult, error) {
	app, u, key, err := s.prepare(ctx, id, in)
	if err != nil {
		return FetchResult{}, errors.Join(approvals.ErrNotMade, err)
	}
	// This is a real I/O timeout, independent of the simulated product clock.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	transport := &http.Transport{DialContext: s.dial, DisableKeepAlives: true, TLSHandshakeTimeout: 10 * time.Second}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// JSON object keys need not use HTTP's canonical casing. Normalize before
	// replacing or stripping credentials so differently cased copies cannot stay.
	headers := make(http.Header)
	for name, values := range in.Headers {
		for _, value := range values {
			headers.Add(name, value)
		}
	}
	if in.Key != "" {
		headers.Set(key.Header, key.Value)
	}
	method, body := in.Method, in.Body
	if method == "" {
		method = http.MethodGet
	}
	for redirects := 0; ; redirects++ {
		if err := s.checkURL(app, u); err != nil {
			return FetchResult{}, err
		}
		request, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
		if err != nil {
			return FetchResult{}, errors.Join(approvals.ErrNotMade, err)
		}
		request.Header = headers.Clone()
		// Host must always follow the URL, even when the page supplies headers.
		request.Header.Del("Host")
		response, err := client.Do(request)
		if err != nil {
			return FetchResult{}, err
		}
		location := response.Header.Get("Location")
		if location != "" && (response.StatusCode == 301 || response.StatusCode == 302 || response.StatusCode == 303 || response.StatusCode == 307 || response.StatusCode == 308) {
			response.Body.Close()
			if redirects >= 10 {
				return FetchResult{}, errors.New("app_fetch_too_many_redirects")
			}
			next, err := u.Parse(location)
			if err != nil {
				return FetchResult{}, ErrInvalid
			}
			next, err = fetchURL(next.String())
			if err != nil {
				return FetchResult{}, err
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
				headers.Del("Content-Type")
				headers.Del("Content-Length")
			}
			u = next
			continue
		}
		data, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			return FetchResult{}, err
		}
		return FetchResult{URL: u.String(), Status: response.StatusCode, Headers: response.Header, Body: data}, nil
	}
}
