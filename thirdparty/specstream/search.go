// Package specstream contains the wire contract for SpecStream Web Search.
package specstream

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"kami/thirdparty/providerhttp"
)

const Endpoint = "https://api.specstream.ai/v1/web-search"

// MaxResults is the largest num the API accepts.
const MaxResults = 20

type Result struct {
	URL        string   `json:"url"`
	Title      string   `json:"title"`
	Snippet    string   `json:"snippet"`
	Published  string   `json:"published"`
	Highlights []string `json:"highlights"`
}

type Data struct {
	Sources []Result `json:"sources"`
}

// Response holds the results under data; the API has no top-level sources.
type Response struct {
	Data *Data `json:"data"`
}

// Search asks for the fast tier.
func Search(ctx context.Context, client *http.Client, endpoint, key, query string, count int) (Response, int, error) {
	input := url.Values{"q": {query}, "num": {strconv.Itoa(count)}, "speed": {"fast"}}
	var output Response
	status, err := providerhttp.Get(ctx, client, endpoint, input, map[string]string{"Authorization": "Bearer " + key}, &output, 4<<20)
	return output, status, err
}
