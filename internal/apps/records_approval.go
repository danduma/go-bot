package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"kami/internal/approvals"
)

const recordWriteApproval = "app.records.write"
const recordApprovalReadSQL = `SELECT approval_id FROM record_approvals WHERE request=?`
const recordApprovalSaveSQL = `INSERT INTO record_approvals(request,approval_id) VALUES(?,?)`

var ErrRecordApprovalUnavailable = errors.New("app_record_approval_unavailable")
var ErrRecordApprovalRefused = errors.New("app_record_approval_refused")
var ErrRecordApprovalFailed = errors.New("app_record_approval_failed")
var ErrRecordApprovalUnclear = errors.New("app_record_approval_unclear")

type RecordBatchResult struct {
	Results  []RecordResult     `json:"results"`
	Position int64              `json:"position"`
	Pending  bool               `json:"pending,omitempty"`
	Approval *approvals.Request `json:"approval,omitempty"`
}

type approvedRecordBatch struct {
	App     string           `json:"app"`
	Changes []RecordMutation `json:"changes"`
}

// UseApprovals is called during Host setup, before the desk starts replaying
// saved approvals. origin is the trusted Host destination for page requests;
// tools supply their own Host turn origin. Neither caller can allow a change.
func (s *Store) UseApprovals(service *approvals.Service, origin func() approvals.Origin) {
	s.deskOrigin = origin
	s.desk = service
	service.Register(recordRestoreApproval, s.restoreAllowed)
	service.Register(deleteApproval, s.deleteAllowed)
	service.Register(recordWriteApproval, func(ctx context.Context, request approvals.Request) (string, error) {
		var saved approvedRecordBatch
		if err := json.Unmarshal(request.Payload, &saved); err != nil {
			return "", errors.Join(approvals.ErrNotMade, err)
		}
		result, err := s.WriteRecords(ctx, saved.App, saved.Changes)
		if err != nil {
			return "", errors.Join(approvals.ErrNotMade, err)
		}
		raw, err := json.Marshal(result)
		return string(raw), err
	})
}

// SubmitRecordBatch is shared by authenticated HTTP and Host tool callers.
func (s *Store) SubmitRecordBatch(ctx context.Context, id string, origin approvals.Origin, batch []RecordMutation) (RecordBatchResult, error) {
	result := RecordBatchResult{}
	if _, err := s.Get(ctx, id); err != nil {
		return result, err
	}
	if RecordBatchNeedsApproval(batch) {
		request, err := s.recordBatchApproval(ctx, id, origin, batch)
		if err != nil {
			return result, err
		}
		switch request.State {
		case approvals.Waiting, approvals.Allowed:
			result.Pending, result.Approval = true, &request
			return result, nil
		case approvals.Refused:
			return result, ErrRecordApprovalRefused
		case approvals.Failed:
			return result, ErrRecordApprovalFailed
		case approvals.Unclear:
			return result, ErrRecordApprovalUnclear
		}
		// Done: WriteRecords returns the durable receipts, without applying twice.
	}

	var err error
	result.Results, err = s.WriteRecords(ctx, id, batch)
	if err == nil {
		result.Position, err = s.RecordPosition(ctx, id)
	}
	return result, err
}

// The durable association lets an offline queue retry the exact same batch
// after a restart without producing another card or hiding the owner's refusal.
func (s *Store) recordBatchApproval(ctx context.Context, id string, origin approvals.Origin, batch []RecordMutation) (approvals.Request, error) {
	s.askMu.Lock()
	defer s.askMu.Unlock()
	service := s.desk
	if service == nil {
		return approvals.Request{}, ErrRecordApprovalUnavailable
	}
	payload, err := json.Marshal(approvedRecordBatch{App: id, Changes: batch})
	if err != nil {
		return approvals.Request{}, err
	}
	app, err := s.Get(ctx, id)
	if err != nil {
		return approvals.Request{}, err
	}
	s.filesMu.RLock()
	defer s.filesMu.RUnlock()
	db, err := s.openRecords(ctx, id)
	if err != nil {
		return approvals.Request{}, err
	}
	defer db.Close()
	var saved string
	err = db.QueryRowContext(ctx, recordApprovalReadSQL, string(payload)).Scan(&saved)
	if err == nil {
		return service.Get(saved)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return approvals.Request{}, err
	}
	request, err := service.Create(approvals.Draft{Kind: recordWriteApproval, Origin: origin, Card: approvals.Card{
		Title: fmt.Sprintf("%s (−%d)", app.Title, recordDeleteCount(batch)), Detail: string(payload), Payload: payload,
	}})
	if err != nil {
		return request, err
	}
	_, err = db.ExecContext(ctx, recordApprovalSaveSQL, string(payload), request.ID)
	return request, recordStorageError(err)
}
