// Package codex creates pictures through cmd/codex-images, which runs the
// signed-in Codex CLI on the computer that hosts Go Bot.
package codex

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	"go-bot/harness/content"
	"go-bot/providers/image/internal/payload"
)

const Path = "/v1/images"
const Header = "X-Go-Bot-Images"
const Timeout = 4 * time.Minute
const name = "Codex"

type Request struct {
	Prompt     string               `json:"prompt"`
	References []content.ImageInput `json:"references,omitempty"`
}

type Response struct {
	Image []byte `json:"image,omitempty"`
	Error string `json:"error,omitempty"`
}

type Client struct {
	URL  string
	HTTP *http.Client
}

func New(url string) *Client {
	// The bridge is on this computer, so the Host's outbound proxy is not used.
	return &Client{URL: url, HTTP: &http.Client{Timeout: Timeout + 30*time.Second, Transport: &http.Transport{}}}
}

func (c *Client) Generate(ctx context.Context, prompt string, references ...content.ImageInput) ([]byte, string, error) {
	body, err := json.Marshal(Request{Prompt: prompt, References: references})
	if err != nil {
		return nil, "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+Path, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(Header, "1")
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, "", payload.RequestError(name, 0, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, "", payload.RequestError(name, response.StatusCode, nil)
	}
	var result Response
	if json.NewDecoder(http.MaxBytesReader(nil, response.Body, payload.ResponseLimit)).Decode(&result) != nil {
		return nil, "", payload.Invalid(name)
	}
	if result.Error != "" {
		return nil, "", payload.Error{Code: "IMAGE_GENERATION_REJECTED", Message: result.Error}
	}
	return payload.Decode(name, base64.StdEncoding.EncodeToString(result.Image), "")
}
