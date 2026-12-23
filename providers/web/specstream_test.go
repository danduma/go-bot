package webproviders

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kami/harness/tools"
	"kami/web"
)

const specstreamFixture = `{"data":{"sources":[{"url":"javascript:invalid","title":"Bad"},{"title":"No address","snippet":"Skipped"},{"url":"https://example.com/report","title":"Fixture","snippet":"Relevant source text","published":"2026-11-01","highlights":["Not used"]},{"url":"https://example.com/highlights","title":"Highlights","snippet":"","published":null,"highlights":["First part.","Second part."]},{"url":"https://example.com/overflow"}],"query":"fixture query"}}`

func checkSpecStreamRequest(t *testing.T, r *http.Request, count int) {
	t.Helper()
	body, _ := io.ReadAll(r.Body)
	query := r.URL.Query()
	if r.Method != http.MethodGet || r.URL.Path != "/v1/web-search" || len(body) != 0 {
		t.Error("unexpected SpecStream search wire request")
		return
	}
	if r.Header.Get("Authorization") != "Bearer fixture-secret" || query.Get("q") != "fixture query" || query.Get("num") != strconv.Itoa(count) || query.Get("speed") != "fast" || len(query) != 3 {
		t.Errorf("incorrect SpecStream search request: %s", r.URL.RawQuery)
	}
	if strings.Contains(r.URL.String(), "fixture-secret") {
		t.Error("key was put into the URL")
	}
}

func TestSpecStreamSearchRequestAndToolProjection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkSpecStreamRequest(t, r, 2)
		io.WriteString(w, specstreamFixture)
	}))
	defer server.Close()
	provider, err := New("specstream", web.Options{BaseURL: server.URL + "/v1/web-search", APIKey: "fixture-secret"})
	if err != nil || provider.Name() != "specstream" {
		t.Fatalf("construct SpecStream search provider: %v", err)
	}
	result, err := provider.Search(t.Context(), web.SearchRequest{Query: " fixture\nquery ", MaxResults: 2})
	if err != nil || len(result.Sources) != 2 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	source := result.Sources[0]
	if source.URL != "https://example.com/report" || source.Title == nil || *source.Title != "Fixture" || source.Snippet == nil || *source.Snippet != "Relevant source text" || source.Summary != nil || source.PublishedAt == nil || *source.PublishedAt != "2026-11-01" || result.Content != nil {
		t.Fatalf("source normalization lost data: %+v", source)
	}
	source = result.Sources[1]
	if source.URL != "https://example.com/highlights" || source.Snippet == nil || *source.Snippet != "First part. Second part." || source.PublishedAt != nil {
		t.Fatalf("highlights did not become the snippet: %+v", source)
	}

	tool := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, specstreamFixture) }))
	defer tool.Close()
	p, _ := New("specstream", web.Options{BaseURL: tool.URL, APIKey: "fixture-secret"})
	text, _, err := (tools.WebSearch{Searcher: p}).ExecutePresented(t.Context(), json.RawMessage(`{"queries":["fixture query"]}`))
	if err != nil || !strings.Contains(text, "https://example.com/report") || !strings.Contains(text, "Relevant source text") {
		t.Fatalf("unexpected tool projection: %s (%v)", text, err)
	}
}

func TestSpecStreamSearchLimitsErrorsAndEmptyResults(t *testing.T) {
	for _, tc := range []struct {
		status      int
		reply, code string
	}{
		{200, `{"data":{"sources":[]}}`, ""}, {200, `{"data":{}}`, ""},
		// Sources outside data are not the API's shape and must not read as no results.
		{200, `{"sources":[{"url":"https://example.com/top"}]}`, "WEB_PROVIDER_FAILED"},
		{200, `{}`, "WEB_PROVIDER_FAILED"}, {200, `{"data":`, "WEB_PROVIDER_FAILED"},
		{401, `{"error":{"code":"unauthorized","message":"fixture-secret"}}`, "WEB_PROVIDER_AUTH"},
		{403, `{"error":{"code":"forbidden","message":"fixture-secret"}}`, "WEB_PROVIDER_AUTH"},
		{402, `{"error":{"code":"insufficient_credit","message":"Out of credit"}}`, "WEB_PROVIDER_QUOTA"},
		{429, `{"error":{"code":"busy","message":"Try again"}}`, "WEB_PROVIDER_RATE_LIMIT"},
		{408, `{}`, "WEB_PROVIDER_FAILED"}, {500, `{}`, "WEB_PROVIDER_FAILED"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			checkSpecStreamRequest(t, r, 20)
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.reply)
		}))
		p, err := New("specstream", web.Options{BaseURL: server.URL + "/v1/web-search", APIKey: "fixture-secret"})
		if err != nil {
			server.Close()
			t.Fatal(err)
		}
		result, err := p.Search(t.Context(), web.SearchRequest{Query: "fixture query", MaxResults: 100})
		server.Close()
		if tc.code == "" {
			if err != nil || len(result.Sources) != 0 {
				t.Fatalf("empty response=%+v err=%v", result, err)
			}
			continue
		}
		failure, ok := err.(*web.Error)
		if !ok || failure.Code != tc.code || strings.Contains(err.Error(), "fixture-secret") {
			t.Fatalf("HTTP %d %s: error=%v", tc.status, tc.reply, err)
		}
	}
}

func TestSpecStreamSearchValidationCancellationRedirectAndSizeLimit(t *testing.T) {
	for _, key := range []string{"", " bad", "bad\nkey", strings.Repeat("x", 4097)} {
		if _, err := New("specstream", web.Options{APIKey: key}); err == nil {
			t.Fatal("invalid key accepted")
		}
	}
	var calls atomic.Int32
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer empty.Close()
	p, _ := New("specstream", web.Options{BaseURL: empty.URL, APIKey: "fixture-secret"})
	if _, err := p.Search(t.Context(), web.SearchRequest{Query: " \n "}); calls.Load() != 0 || !isWebError(err, "WEB_INVALID_QUERY") {
		t.Fatalf("blank query reached upstream: %v", err)
	}

	var followed atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { followed.Add(1) }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	p, _ = New("specstream", web.Options{BaseURL: redirect.URL, APIKey: "fixture-secret"})
	if _, err := p.Search(t.Context(), web.SearchRequest{Query: "fixture"}); err == nil || followed.Load() != 0 {
		t.Fatal("credential redirect was followed")
	}

	for _, size := range []int{4 << 20, (4 << 20) + 1} {
		prefix, suffix := `{"data":{"sources":[{"url":"https://example.com/large","snippet":"`, `"}]}}`
		reply := prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix
		large := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, reply) }))
		p, _ = New("specstream", web.Options{BaseURL: large.URL, APIKey: "fixture-secret"})
		result, err := p.Search(t.Context(), web.SearchRequest{Query: "fixture"})
		large.Close()
		if size > 4<<20 {
			if !isWebError(err, "WEB_PROVIDER_FAILED") {
				t.Fatalf("oversized response accepted: %v", err)
			}
		} else if err != nil || len(result.Sources) != 1 {
			t.Fatalf("response at the size limit rejected: %v", err)
		}
	}

	started := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer slow.Close()
	p, _ = New("specstream", web.Options{BaseURL: slow.URL, APIKey: "fixture-secret"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := p.Search(ctx, web.SearchRequest{Query: "fixture"}); result <- err }()
	<-started
	cancel()
	select {
	case err := <-result:
		if failure, ok := err.(*web.Error); !ok || failure.Code != "WEB_ABORTED" {
			t.Fatalf("cancellation=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("request did not cancel")
	}
}
