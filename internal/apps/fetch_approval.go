package apps

import (
	"context"
	"encoding/json"
	"errors"

	"kami/internal/approvals"
)

const fetchApprovalKind = "app.fetch"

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
		result, err := s.execute(ctx, saved.App, saved.Request)
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(result)
		return string(raw), err
	})
}

func (s *FetchService) requestApproval(id string, app FetchApp, in FetchRequest) (FetchResult, error) {
	if s.options.Approvals == nil {
		return FetchResult{}, ErrFetchApprovalUnavailable
	}
	payload, err := json.Marshal(approvedFetch{App: id, Request: in})
	if err != nil {
		return FetchResult{}, err
	}
	request, err := s.options.Approvals.Create(approvals.Draft{
		Kind: fetchApprovalKind, Origin: app.Origin,
		Card: approvals.Card{Title: in.Method + " " + in.URL, Detail: string(payload), Payload: payload},
	})
	if err != nil {
		return FetchResult{}, err
	}
	return FetchResult{Pending: true, Approval: &request}, nil
}
