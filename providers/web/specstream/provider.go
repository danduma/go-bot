package specstream

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"kami/internal/providersettings"
	"kami/providers/web/internal/standard"
	"kami/thirdparty/providerhttp"
	api "kami/thirdparty/specstream"
	"kami/web"
)

const ID = "specstream"
const name = "SpecStream"

type Provider struct {
	endpoint, key string
	http          *http.Client
}

func New(options web.Options) (web.SearchProvider, error) {
	if options.APIKey == "" || !providersettings.ValidAPIKey(options.APIKey) {
		return nil, errors.New("invalid SpecStream API key")
	}
	endpoint := options.BaseURL
	if endpoint == "" {
		endpoint = api.Endpoint
	}
	return &Provider{endpoint, options.APIKey, providerhttp.New(30 * time.Second)}, nil
}

func (*Provider) Name() string { return ID }

func (p *Provider) Search(ctx context.Context, request web.SearchRequest) (web.SearchResult, error) {
	query := web.CollapseSpace(request.Query)
	if query == "" {
		return web.SearchResult{}, &web.Error{Code: "WEB_INVALID_QUERY", Message: "SpecStream requires a non-empty search query."}
	}
	count := min(standard.Count(request), api.MaxResults)
	response, status, err := api.Search(ctx, p.http, p.endpoint, p.key, query, count)
	if err := standard.Failed(name, status, err); err != nil {
		return web.SearchResult{}, err
	}
	if response.Data == nil {
		return web.SearchResult{}, standard.Invalid(name)
	}
	result := web.SearchResult{Sources: make([]web.SearchSource, 0, min(count, len(response.Data.Sources)))}
	for _, row := range response.Data.Sources {
		snippet := row.Snippet
		if strings.TrimSpace(snippet) == "" {
			snippet = strings.Join(row.Highlights, " ")
		}
		if source, ok := standard.Source(row.URL, row.Title, snippet, "", row.Published); ok {
			result.Sources = append(result.Sources, source)
			if len(result.Sources) == count {
				break
			}
		}
	}
	return result, nil
}
