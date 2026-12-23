package specstream

import (
	"testing"

	api "kami/thirdparty/specstream"
	"kami/web"
)

func TestNewUsesTheSearchEndpoint(t *testing.T) {
	provider, err := New(web.Options{APIKey: "fixture-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if got := provider.(*Provider).endpoint; got != api.Endpoint {
		t.Errorf("endpoint %q, want %q", got, api.Endpoint)
	}
	if api.Endpoint != "https://api.specstream.ai/v1/web-search" || api.MaxResults != 20 {
		t.Fatal("SpecStream endpoint or result cap changed")
	}
}
