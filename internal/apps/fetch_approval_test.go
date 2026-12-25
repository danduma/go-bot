package apps

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"kami/internal/approvals"
)

// approvedChange asks for a change with a stored key, allows it, and returns the
// card and the report that reaches the chat.
func approvedChange(t *testing.T, s *FetchService, target string, in FetchRequest) (card, report approvals.Request) {
	t.Helper()
	reports := make(chan approvals.Request, 1)
	desk, err := approvals.Open(approvals.Options{Path: filepath.Join(t.TempDir(), "approvals.db"),
		Report: func(_ context.Context, r approvals.Request) error { reports <- r; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { desk.Close(context.Background()) })
	s.options.Key = func(context.Context, string, string) (FetchKey, error) {
		return FetchKey{Address: target, Header: "X-Api-Key", Value: "Bearer synthetic-secret"}, nil
	}
	s.UseApprovals(desk)
	if err := desk.Start(); err != nil {
		t.Fatal(err)
	}
	in.Key = "weather"
	got, err := s.Fetch(context.Background(), "app", in)
	if err != nil || !got.Pending {
		t.Fatalf("request: %+v, %v", got, err)
	}
	if _, err := desk.Answer(got.Approval.ID, got.Approval.Hash, true); err != nil {
		t.Fatal(err)
	}
	select {
	case report = <-reports:
	case <-t.Context().Done():
		t.Fatal("approval did not finish")
	}
	return *got.Approval, report
}

func TestFetchApprovalReportsWhatHappened(t *testing.T) {
	for _, test := range []struct {
		status  int
		state   string
		outcome string
	}{
		{200, approvals.Done, "HTTP 200 OK\nanswer text"},
		{304, approvals.Unclear, "HTTP 304 Not Modified"},
		{403, approvals.Failed, "HTTP 403 Forbidden\nanswer text"},
		{408, approvals.Unclear, "HTTP 408 Request Timeout\nanswer text"},
		{500, approvals.Unclear, "HTTP 500 Internal Server Error\nanswer text"},
	} {
		t.Run(http.StatusText(test.status), func(t *testing.T) {
			s, target, calls := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				io.WriteString(w, "answer text")
			})
			_, report := approvedChange(t, s, target, FetchRequest{URL: target, Method: "POST"})
			if report.State != test.state || !strings.HasSuffix(report.Outcome, test.outcome) || calls.Load() != 1 {
				t.Fatalf("%s: %q, dials %d", report.State, report.Outcome, calls.Load())
			}
		})
	}
}

// The status after such a redirect is that of another page, not of the change.
func TestFetchApprovalAfterRedirectToPage(t *testing.T) {
	for _, status := range []int{200, 404} {
		s, target, _ := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "POST" {
				http.Redirect(w, r, "/page", http.StatusFound)
				return
			}
			w.WriteHeader(status)
		})
		if _, report := approvedChange(t, s, target, FetchRequest{URL: target, Method: "POST"}); report.State != approvals.Unclear {
			t.Fatalf("page %d: %s %q", status, report.State, report.Outcome)
		}
	}
}

func TestFetchApprovalConnectionFailures(t *testing.T) {
	in := func(target string) FetchRequest { return FetchRequest{URL: target, Method: "POST"} }

	s, target, _ := fetchFixture(t, func(http.ResponseWriter, *http.Request) {})
	s.dialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("synthetic dial failure")
	}
	if _, report := approvedChange(t, s, target, in(target)); report.State != approvals.Failed {
		t.Fatalf("no connection: %s %q", report.State, report.Outcome)
	}

	s, target, _ = fetchFixture(t, func(http.ResponseWriter, *http.Request) {})
	s.lookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	if _, report := approvedChange(t, s, target, in(target)); report.State != approvals.Failed {
		t.Fatalf("refused address: %s %q", report.State, report.Outcome)
	}

	// The request arrived, so nobody knows what the service did with it.
	s, target, _ = fetchFixture(t, func(w http.ResponseWriter, r *http.Request) { panic(http.ErrAbortHandler) })
	if _, report := approvedChange(t, s, target, in(target)); report.State != approvals.Unclear {
		t.Fatalf("lost answer: %s %q", report.State, report.Outcome)
	}
}

func TestFetchApprovalCardIsReadableAndSendsExactBytes(t *testing.T) {
	long := strings.Repeat("ż", maxFetchDetail+5)
	for _, test := range []struct{ name, kind, body, shown string }{
		{"text", "application/json", `{"city":"Łódź","note":"a < b"}`, `{"city":"Łódź","note":"a < b"}`},
		{"binary", "image/png", "\x89PNG\x00\xff", "[Data that is not text: 6 bytes, image/png]"},
		{"long", "text/plain", long, long[:2*maxFetchDetail] + "\n[Not shown: the last 10 of 24010 bytes]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var sent []byte
			s, target, _ := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) { sent, _ = io.ReadAll(r.Body) })
			card, report := approvedChange(t, s, target, FetchRequest{URL: target + "/update", Method: "POST", Body: []byte(test.body),
				Headers: http.Header{"content-type": {test.kind}, "x-api-key": {"page-key"}, "cookie": {"session=page-cookie"}, "host": {"other.test"}}})
			want := "POST " + target + "/update\nContent-Type: " + test.kind + "\nCookie: [set by the app, not shown]\n" +
				"X-Api-Key: [stored key \"weather\"]\n\n" + test.shown
			if card.Detail != want {
				t.Errorf("detail = %q\nwant %q", card.Detail, want)
			}
			if report.State != approvals.Done || !bytes.Equal(sent, []byte(test.body)) {
				t.Errorf("%s, sent %d bytes, want %d", report.State, len(sent), len(test.body))
			}
		})
	}
}

func TestFetchApprovalOutcomeIsReadable(t *testing.T) {
	for _, test := range []struct{ name, kind, body, want string }{
		{"echoed key", "application/json", `{"sent":"Bearer synthetic-secret","key":"synthetic-secret"}`, "HTTP 403 Forbidden\n" + `{"sent":"[stored key]","key":"[stored key]"}`},
		{"binary", "image/png", "\x89PNG\x00\xff", "HTTP 403 Forbidden\n[Data that is not text: 6 bytes, image/png]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, target, _ := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", test.kind)
				w.Header().Set("Set-Cookie", "session=service-cookie")
				w.WriteHeader(http.StatusForbidden)
				io.WriteString(w, test.body)
			})
			_, report := approvedChange(t, s, target, FetchRequest{URL: target, Method: "POST"})
			if !strings.HasSuffix(report.Outcome, "\n"+test.want) {
				t.Fatalf("outcome = %q", report.Outcome)
			}
		})
	}
	// The key straddles the cut, so a part of it would stay if the text were cut first.
	body := strings.Repeat("é", maxFetchOutcome-len("HTTP 200 OK\n")-8) + "synthetic-secret" + strings.Repeat("é", 100)
	s, target, _ := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
	_, report := approvedChange(t, s, target, FetchRequest{URL: target, Method: "POST"})
	if utf8.RuneCountInString(report.Outcome) != maxFetchOutcome || !strings.HasSuffix(report.Outcome, "…") || strings.Contains(report.Outcome, "synth") {
		t.Fatalf("clipped outcome ends in %q", report.Outcome[len(report.Outcome)-40:])
	}
}
