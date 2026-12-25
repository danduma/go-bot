package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"kami/internal/approvals"
)

const fetchApprovalKind = "app.fetch"

const (
	maxFetchDetail  = 12000 // characters of a body on the card
	maxFetchOutcome = 8000  // characters of an answer that go into the chat
)

type approvedFetch struct {
	App     string       `json:"app"`
	Request FetchRequest `json:"request"`
}

// UseApprovals registers execution before approvals.Start, including after a
// restart. The saved payload has a key reference, never the stored secret.
func (s *FetchService) UseApprovals(service *approvals.Service) {
	s.options.Approvals = service
	service.Register(fetchApprovalKind, func(ctx context.Context, request approvals.Request) (string, error) {
		var saved approvedFetch
		if err := json.Unmarshal(request.Payload, &saved); err != nil {
			return "", errors.Join(approvals.ErrNotMade, err)
		}
		answer, err := s.execute(ctx, saved.App, saved.Request)
		if err != nil {
			if !answer.connected && !errors.Is(err, approvals.ErrNotMade) {
				err = fmt.Errorf("%w: %w", approvals.ErrNotMade, err)
			}
			return "", err
		}
		outcome := fetchOutcome(answer)
		if err := fetchSettled(answer); err != nil {
			return "", fmt.Errorf("%w\n%s", err, outcome)
		}
		return outcome, nil
	})
}

// fetchSettled says what an answer means for the change: nil when it was made,
// ErrNotMade when it was refused, and another error when that is not certain.
func fetchSettled(answer fetchAnswer) error {
	switch {
	case answer.replaced:
		// The status belongs to the page that was read afterwards.
		return errors.New("the service sent Kami to another page and did not say whether the change was made")
	case answer.Status >= 400 && answer.Status < 500 && answer.Status != http.StatusRequestTimeout:
		return fmt.Errorf("%w: the service refused the request", approvals.ErrNotMade)
	case answer.Status >= 300:
		return errors.New("the service did not say whether the change was made")
	}
	return nil
}

// fetchOutcome is the answer as the chat shows it. Some services repeat the key
// they were sent, so it is taken out before the text is cut.
func fetchOutcome(answer fetchAnswer) string {
	text := fmt.Sprintf("HTTP %d %s", answer.Status, http.StatusText(answer.Status))
	if len(answer.Body) > 0 {
		text += "\n" + fetchBody(answer.Body, answer.Headers.Get("Content-Type"))
	}
	secret := strings.TrimSpace(answer.secret)
	_, token, _ := strings.Cut(secret, " ") // "Bearer abc" may come back as "abc".
	for _, value := range []string{secret, strings.TrimSpace(token)} {
		if value != "" {
			text = strings.ReplaceAll(text, value, "[stored key]")
		}
	}
	if runes := []rune(text); len(runes) > maxFetchOutcome {
		text = string(runes[:maxFetchOutcome-1]) + "…"
	}
	return text
}

func fetchBody(body []byte, kind string) string {
	if utf8.Valid(body) && !slices.Contains(body, 0) {
		return string(body)
	}
	if kind == "" {
		kind = "unknown type"
	}
	return fmt.Sprintf("[Data that is not text: %d bytes, %s]", len(body), kind)
}

// fetchDetail shows the request as it will be sent. The exact bytes are in the
// payload. Credentials are named, but their values stay off the card.
func fetchDetail(in FetchRequest, keyHeader string) string {
	headers := fetchHeaders(in.Headers)
	kind := headers.Get("Content-Type")
	for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie"} {
		if headers.Get(name) != "" {
			headers.Set(name, "[set by the app, not shown]")
		}
	}
	headers.Set(keyHeader, fmt.Sprintf("[stored key %q]", in.Key))
	detail := in.Method + " " + in.URL
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		detail += "\n" + name + ": " + strings.Join(headers[name], ", ")
	}
	if len(in.Body) == 0 {
		return detail
	}
	body := fetchBody(in.Body, kind)
	if runes := []rune(body); len(runes) > maxFetchDetail {
		cut := string(runes[:maxFetchDetail])
		body = fmt.Sprintf("%s\n[Not shown: the last %d of %d bytes]", cut, len(body)-len(cut), len(body))
	}
	return detail + "\n\n" + body
}

func (s *FetchService) requestApproval(id string, app FetchApp, in FetchRequest, keyHeader string) (FetchResult, error) {
	if s.options.Approvals == nil {
		return FetchResult{}, ErrFetchApprovalUnavailable
	}
	payload, err := json.Marshal(approvedFetch{App: id, Request: in})
	if err != nil {
		return FetchResult{}, err
	}
	request, err := s.options.Approvals.Create(approvals.Draft{
		Kind: fetchApprovalKind, Origin: app.Origin,
		Card: approvals.Card{Title: in.Method + " " + in.URL, Detail: fetchDetail(in, keyHeader), Payload: payload},
	})
	if err != nil {
		return FetchResult{}, err
	}
	return FetchResult{Pending: true, Approval: &request}, nil
}
