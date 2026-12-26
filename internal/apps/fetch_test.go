package apps

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"kami/internal/approvals"
)

// Only the physical dial is redirected to loopback. Production address checks
// still see the synthetic DNS answers and run before any connection is made.
func fetchFixture(t *testing.T, handler http.HandlerFunc) (*FetchService, string, *atomic.Int32) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	calls := &atomic.Int32{}
	s := NewFetchService(FetchOptions{App: func(context.Context, string) (FetchApp, error) {
		return FetchApp{Origin: approvals.Origin{Chat: "app-chat"}}, nil
	}})
	s.lookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.168.77.20")}, nil
	}
	s.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		calls.Add(1)
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	return s, "http://weather.test", calls
}

func TestFetchHomeNetworkAndResponse(t *testing.T) {
	s, target, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		io.WriteString(w, `{"temperature":21}`)
	})
	got, err := s.Fetch(context.Background(), "owner-app", FetchRequest{URL: target})
	if err != nil || got.Status != 201 || string(got.Body) != `{"temperature":21}` || calls.Load() != 1 {
		t.Fatalf("fetch = %+v, %v; dials %d", got, err, calls.Load())
	}
}

func TestFetchOwnerHomeAddressRanges(t *testing.T) {
	for _, address := range []string{"10.42.0.20", "172.16.0.20", "192.168.77.20", "169.254.50.20", "fd12:3456::20", "fe80::20%en0"} {
		t.Run(address, func(t *testing.T) {
			s, target, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
			s.lookupIP = func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(address)}, nil
			}
			got, err := s.Fetch(context.Background(), "owner-app", FetchRequest{URL: target})
			if err != nil || got.Status != 204 || calls.Load() != 1 {
				t.Fatalf("home device: %+v, %v, dials %d", got, err, calls.Load())
			}
		})
	}
}

func TestFetchAddressScope(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1", "0.0.0.0", "169.254.169.254", "169.254.170.2", "169.254.170.23", "169.254.0.23", "169.254.42.42", "100.100.100.200", "fd00:ec2::254", "fd00:ec2::23", "192.168.77.1", "172.25.1.2"} {
		t.Run(address, func(t *testing.T) {
			s, target, calls := fetchFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("blocked address reached server") })
			s.options.HostIPs = []netip.Addr{netip.MustParseAddr("192.168.77.1")}
			s.options.ContainerNetworks = []netip.Prefix{netip.MustParsePrefix("172.25.0.0/16")}
			s.lookupIP = func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(address)}, nil
			}
			_, err := s.Fetch(context.Background(), "owner-app", FetchRequest{URL: target})
			if !errors.Is(err, ErrFetchAddress) || calls.Load() != 0 {
				t.Fatalf("error %v, dials %d", err, calls.Load())
			}
		})
	}
}

func TestFetchMarketManifestAndRedirect(t *testing.T) {
	s, target, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://other.test/private", http.StatusFound)
	})
	var manifest FetchManifest
	if err := json.Unmarshal([]byte(`{"network":["http://weather.test/api"]}`), &manifest); err != nil {
		t.Fatal(err)
	}
	s.options.App = func(context.Context, string) (FetchApp, error) {
		return FetchApp{Market: true, Addresses: manifest.Network}, nil
	}
	s.lookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
	}
	for _, suffix := range []string{"/private", "/api-escape", "/api/../private", "/api%2f..%2fprivate"} {
		_, err := s.Fetch(context.Background(), "market-app", FetchRequest{URL: target + suffix})
		if !errors.Is(err, ErrFetchAddress) {
			t.Fatalf("%s: %v", suffix, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("manifest escape dialed %d times", calls.Load())
	}
	_, err := s.Fetch(context.Background(), "market-app", FetchRequest{URL: target + "/api/today"})
	if !errors.Is(err, ErrFetchAddress) || calls.Load() != 1 {
		t.Fatalf("redirect: %v, dials %d", err, calls.Load())
	}
}

// A name in kami.json can point anywhere, so the list alone does not keep a
// market app out of the home network.
func TestFetchMarketReachesOnlyPublicAddresses(t *testing.T) {
	const public = "93.184.215.14"
	for _, test := range []struct {
		name  string
		hops  [][]string // DNS answers, one for each hop
		dials int32
		ok    bool
	}{
		{"public", [][]string{{public}}, 1, true},
		{"public redirect", [][]string{{public}, {"2606:2800:21f:cb07::1"}}, 2, true},
		{"home device", [][]string{{"192.168.77.20"}}, 0, false},
		{"mapped home device", [][]string{{"::ffff:192.168.77.20"}}, 0, false},
		{"link-local", [][]string{{"169.254.50.20"}}, 0, false},
		{"unique local", [][]string{{"fd12:3456::20"}}, 0, false},
		{"shared range", [][]string{{"100.64.0.20"}}, 0, false},
		{"mixed answer", [][]string{{public, "10.42.0.20"}}, 0, false},
		{"redirect to home device", [][]string{{public}, {"192.168.77.20"}}, 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, target, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/start" && len(test.hops) > 1 {
					http.Redirect(w, r, "http://second.test/end", http.StatusFound)
				}
			})
			s.options.App = func(context.Context, string) (FetchApp, error) {
				return FetchApp{Market: true, Addresses: []string{target, "http://second.test"}}, nil
			}
			s.lookupIP = func(_ context.Context, host string) ([]netip.Addr, error) {
				hop := test.hops[0]
				if host == "second.test" {
					hop = test.hops[1]
				}
				var out []netip.Addr
				for _, address := range hop {
					out = append(out, netip.MustParseAddr(address))
				}
				return out, nil
			}
			_, err := s.Fetch(context.Background(), "market-app", FetchRequest{URL: target + "/start"})
			if test.ok && err != nil || !test.ok && !errors.Is(err, ErrFetchAddress) || calls.Load() != test.dials {
				t.Fatalf("error %v, dials %d", err, calls.Load())
			}
		})
	}
	s, _, calls := fetchFixture(t, func(http.ResponseWriter, *http.Request) {})
	s.options.App = func(context.Context, string) (FetchApp, error) {
		return FetchApp{Market: true, Addresses: []string{"http://192.168.77.20"}}, nil
	}
	if _, err := s.Fetch(context.Background(), "market-app", FetchRequest{URL: "http://192.168.77.20/"}); !errors.Is(err, ErrFetchAddress) || calls.Load() != 0 {
		t.Fatalf("listed home address: %v, dials %d", err, calls.Load())
	}
}

func TestFetchMarketReachesGrantedHomeOrigins(t *testing.T) {
	const listed, granted = "http://weather.test", "http://home.test:8123"
	s, _, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if to := r.URL.Query().Get("to"); to != "" {
			http.Redirect(w, r, to, http.StatusFound)
		}
	})
	s.options.HostIPs = []netip.Addr{netip.MustParseAddr("192.168.77.1")}
	s.options.ContainerNetworks = []netip.Prefix{netip.MustParsePrefix("172.25.0.0/16")}
	s.options.App = func(context.Context, string) (FetchApp, error) {
		return FetchApp{Market: true, Addresses: []string{listed + "/api", "http://public.test"}, GrantedOrigins: []string{
			granted, "http://192.168.77.20", "http://169.254.169.254", "http://172.25.1.2", "http://192.168.77.1", "http://127.0.0.1", "http://metadata.test"}}, nil
	}
	s.lookupIP = func(_ context.Context, host string) ([]netip.Addr, error) {
		address := map[string]string{"public.test": "93.184.215.14", "metadata.test": "169.254.169.254"}[host]
		if address == "" {
			address = "192.168.77.20" // Also for the name that kami.json lists.
		}
		return []netip.Addr{netip.MustParseAddr(address)}, nil
	}
	for _, test := range []struct {
		url   string
		dials int32
		ok    bool
	}{
		{granted + "/any/path", 1, true},
		{"http://HOME.test:8123/", 1, true},
		{"http://192.168.77.20:80/", 1, true},
		{"http://home.test/", 0, false},
		{"https://home.test:8123/", 0, false},
		{listed + "/api", 0, false},
		{"http://public.test/?to=" + granted, 2, true},
		{"http://public.test/?to=" + listed + "/api", 1, false},
		{granted + "/?to=" + granted + "/next", 2, true},
		{granted + "/?to=http://public.test", 2, true},
		{granted + "/?to=" + listed + "/api", 1, false}, // What one hop may do is not for the next.
		{granted + "/?to=http://other.test", 1, false},
		{granted + "/?to=http://192.168.77.21", 1, false},
		{"http://169.254.169.254/", 0, false},
		{"http://metadata.test/", 0, false},
		{"http://172.25.1.2/", 0, false},
		{"http://192.168.77.1/", 0, false},
		{"http://127.0.0.1/", 0, false},
	} {
		calls.Store(0)
		_, err := s.Fetch(context.Background(), "market-app", FetchRequest{URL: test.url})
		if test.ok && err != nil || !test.ok && !errors.Is(err, ErrFetchAddress) || calls.Load() != test.dials {
			t.Errorf("%s: error %v, dials %d", test.url, err, calls.Load())
		}
	}

	var work sync.WaitGroup
	for range 20 {
		work.Go(func() {
			if _, err := s.Fetch(context.Background(), "market-app", FetchRequest{URL: granted}); err != nil {
				t.Errorf("granted: %v", err)
			}
		})
		work.Go(func() {
			if _, err := s.Fetch(context.Background(), "market-app", FetchRequest{URL: listed + "/api"}); !errors.Is(err, ErrFetchAddress) {
				t.Errorf("listed only: %v", err)
			}
		})
	}
	work.Wait()
}

func TestFetchRechecksDNSAndPinsDial(t *testing.T) {
	s, target, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
	})
	var lookups int
	s.lookupIP = func(context.Context, string) ([]netip.Addr, error) {
		lookups++
		if lookups == 1 {
			return []netip.Addr{netip.MustParseAddr("192.168.77.20")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	s.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "192.168.77.20:80" {
			t.Errorf("unpinned dial %q", address)
		}
		calls.Add(1)
		return nil, errors.New("synthetic dial stopped")
	}
	_, _ = s.Fetch(context.Background(), "app", FetchRequest{URL: target})
	_, err := s.Fetch(context.Background(), "app", FetchRequest{URL: target})
	if !errors.Is(err, ErrFetchAddress) || calls.Load() != 1 {
		t.Fatalf("DNS change: %v, dials %d", err, calls.Load())
	}
}

func TestFetchRedirectToHost(t *testing.T) {
	s, target, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1/private", http.StatusFound)
	})
	_, err := s.Fetch(context.Background(), "app", FetchRequest{URL: target})
	if !errors.Is(err, ErrFetchAddress) || calls.Load() != 1 {
		t.Fatalf("host redirect: %v, dials %d", err, calls.Load())
	}
}

func TestFetchStoredKeyApproval(t *testing.T) {
	var hits atomic.Int32
	s, target, _ := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic" || r.Method != "POST" {
			t.Errorf("wrong approved request: %s %v", r.Method, r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != "exact body" {
			t.Errorf("approved body = %q", body)
		}
		hits.Add(1)
		io.WriteString(w, "saved")
	})
	reports := make(chan approvals.Request, 2)
	desk, err := approvals.Open(approvals.Options{Path: filepath.Join(t.TempDir(), "approvals.db"), Report: func(_ context.Context, r approvals.Request) error { reports <- r; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { desk.Close(context.Background()) })
	s.options.Key = func(_ context.Context, app, ref string) (FetchKey, error) {
		if app != "app" || ref != "weather" {
			return FetchKey{}, ErrNotFound
		}
		return FetchKey{Address: target, Header: "Authorization", Value: "Bearer synthetic"}, nil
	}
	s.UseApprovals(desk)
	if err := desk.Start(); err != nil {
		t.Fatal(err)
	}
	got, err := s.Fetch(context.Background(), "app", FetchRequest{URL: target + "/update", Method: "POST", Key: "weather", Body: []byte("exact body")})
	if err != nil || !got.Pending || got.Approval == nil || hits.Load() != 0 {
		t.Fatalf("before approval: %+v %v hits %d", got, err, hits.Load())
	}
	if strings.Contains(got.Approval.Detail, "synthetic") {
		t.Fatal("key leaked in card")
	}
	if got.Approval.Origin.Chat != "app-chat" {
		t.Fatalf("wrong origin: %+v", got.Approval.Origin)
	}
	if _, err := desk.Answer(got.Approval.ID, got.Approval.Hash, true); err != nil {
		t.Fatal(err)
	}
	select {
	case report := <-reports:
		if report.State != approvals.Done || hits.Load() != 1 {
			t.Fatalf("report %+v, hits %d", report, hits.Load())
		}
	case <-t.Context().Done():
		t.Fatal("approval did not finish")
	}
	if _, err := desk.Answer(got.Approval.ID, got.Approval.Hash, true); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("approval repeated: %d", hits.Load())
	}
}

func TestFetchRedirectRechecksDNS(t *testing.T) {
	s, target, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
	})
	var lookups atomic.Int32
	s.lookupIP = func(context.Context, string) ([]netip.Addr, error) {
		if lookups.Add(1) == 1 {
			return []netip.Addr{netip.MustParseAddr("192.168.77.20")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
	}
	_, err := s.Fetch(context.Background(), "app", FetchRequest{URL: target})
	if !errors.Is(err, ErrFetchAddress) || calls.Load() != 1 || lookups.Load() != 2 {
		t.Fatalf("rebound redirect: %v, dials %d, lookups %d", err, calls.Load(), lookups.Load())
	}
}

func TestFetchStoredKeyReadsAndRefusal(t *testing.T) {
	var hits atomic.Int32
	s, target, _ := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "synthetic" || len(r.Header.Values("X-Api-Key")) != 1 {
			t.Errorf("missing stored key: %v", r.Header)
		}
		hits.Add(1)
	})
	s.options.Key = func(context.Context, string, string) (FetchKey, error) {
		return FetchKey{Address: target, Header: "X-Api-Key", Value: "synthetic"}, nil
	}
	for _, method := range []string{"GET", "HEAD"} {
		if _, err := s.Fetch(context.Background(), "app", FetchRequest{URL: target, Method: method, Key: "key", Headers: http.Header{"x-api-key": {"page-supplied"}}}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.Fetch(context.Background(), "app", FetchRequest{URL: target, Method: "DELETE", Key: "key"})
	if !errors.Is(err, ErrFetchApprovalUnavailable) || hits.Load() != 2 {
		t.Fatalf("ungated write: %v, hits %d", err, hits.Load())
	}
	desk, err := approvals.Open(approvals.Options{Path: filepath.Join(t.TempDir(), "approvals.db"), Report: func(context.Context, approvals.Request) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { desk.Close(context.Background()) })
	s.UseApprovals(desk)
	got, err := s.Fetch(context.Background(), "app", FetchRequest{URL: target, Method: "DELETE", Key: "key"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := desk.Answer(got.Approval.ID, got.Approval.Hash, false); err != nil {
		t.Fatal(err)
	}
	saved, err := desk.Get(got.Approval.ID)
	if err != nil || saved.State != approvals.Refused || hits.Load() != 2 {
		t.Fatalf("refusal: %+v, %v, hits %d", saved, err, hits.Load())
	}
}

func TestFetchApprovalSurvivesRestart(t *testing.T) {
	s, target, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "synthetic" {
			t.Errorf("missing stored key after restart")
		}
	})
	s.options.Key = func(context.Context, string, string) (FetchKey, error) {
		return FetchKey{Address: target, Header: "X-Api-Key", Value: "synthetic"}, nil
	}
	reports := make(chan approvals.Request, 1)
	opts := approvals.Options{Path: filepath.Join(t.TempDir(), "approvals.db"), Report: func(_ context.Context, r approvals.Request) error { reports <- r; return nil }}
	desk, err := approvals.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	s.UseApprovals(desk)
	got, err := s.Fetch(context.Background(), "app", FetchRequest{URL: target, Method: "PATCH", Key: "key"})
	if err != nil {
		t.Fatal(err)
	}
	if err := desk.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	desk, err = approvals.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { desk.Close(context.Background()) })
	s.UseApprovals(desk)
	if err := desk.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := desk.Answer(got.Approval.ID, got.Approval.Hash, true); err != nil {
		t.Fatal(err)
	}
	select {
	case report := <-reports:
		if report.State != approvals.Done || calls.Load() != 1 {
			t.Fatalf("restart: %+v, dials %d", report, calls.Load())
		}
	case <-t.Context().Done():
		t.Fatal("restarted approval did not finish")
	}
}

func TestFetchStoredKeyOriginAndOwnerAllowance(t *testing.T) {
	s, target, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://other.test/result", 307)
			return
		}
		if r.Host == "other.test" && r.Header.Get("X-Api-Key") != "" {
			t.Error("key crossed origin")
		}
	})
	s.options.Key = func(context.Context, string, string) (FetchKey, error) {
		return FetchKey{Address: target, Header: "X-Api-Key", Value: "synthetic"}, nil
	}
	s.options.ChangesAllowed = func(_ context.Context, app, address string) (bool, error) {
		return app == "app" && address == target, nil
	}
	_, err := s.Fetch(context.Background(), "app", FetchRequest{URL: target + "/redirect", Method: "POST", Key: "key"})
	if err != nil || calls.Load() != 2 {
		t.Fatalf("allowed redirect: %v dials %d", err, calls.Load())
	}
	_, err = s.Fetch(context.Background(), "app", FetchRequest{URL: "http://other.test", Key: "key"})
	if !errors.Is(err, ErrFetchAddress) {
		t.Fatalf("key scope: %v", err)
	}
}
