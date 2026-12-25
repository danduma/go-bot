package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/internal/approvals"
)

func TestRecordHTTPBatchFeedAndRefusal(t *testing.T) {
	s, _ := testStore(t)
	a, _ := s.Create(t.Context(), "A", "")
	b, _ := s.Create(t.Context(), "B", "")
	call := func(method, app, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(method, "/v1/apps/"+app+path, bytes.NewBufferString(body)))
		return w
	}
	body := `{"changes":[{"changeId":"one","operation":"put","collection":"items","id":"1","value":{"title":"saved"}}]}`
	if w := call("POST", a.ID, "/records", body); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("POST", a.ID, "/records", body); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"replayed":true`)) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", a.ID, "/records/changes?after=0&limit=1", ""); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"position":1`)) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", b.ID, "/records/items/1", ""); w.Code != 404 {
		t.Fatal("cross app read", w.Code)
	}
	if w := call("POST", a.ID, "/records", `{"changes":[{"changeId":"one","operation":"put","collection":"items","id":"1","value":{}}]}`); w.Code != 409 || !bytes.Contains(w.Body.Bytes(), []byte("app_record_change_id_reused")) {
		t.Fatal("refusal hidden", w.Code, w.Body.String())
	}
	for _, path := range []string{"/records/changes?after=-1", "/records/changes?after=bad", "/records/items?where=[]", "/records/items?limit=-1"} {
		if w := call("GET", a.ID, path, ""); w.Code != 400 {
			t.Fatal(path, w.Code)
		}
	}
	if w := call("PUT", a.ID, "/data", `{"value":{}}`); w.Code != 404 {
		t.Fatal("blob API still exposed", w.Code)
	}
	if w := call("GET", a.ID, "/export", ""); w.Code != 200 || !bytes.HasPrefix(w.Body.Bytes(), []byte("PK")) {
		t.Fatal("export", w.Code)
	}
	if w := call("POST", a.ID, "/records", `{"changes":[{"changeId":"reserved","operation":"put","collection":"changes","id":"1","value":{}}]}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", a.ID, "/records?collection=changes", ""); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"collection":"changes"`)) {
		t.Fatal("reserved collection cannot be listed", w.Code, w.Body.String())
	}
	if w := call("POST", a.ID, "/records", `{"changes":[]}`); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"results":[]`)) {
		t.Fatal("empty batch", w.Code, w.Body.String())
	}

}

func TestRecordBatchWaitsForActualOwnerApproval(t *testing.T) {
	s, _ := testStore(t)
	a, _ := s.Create(t.Context(), "Meals", "")
	reports := make(chan approvals.Request, 4)
	service, err := approvals.Open(approvals.Options{Path: filepath.Join(t.TempDir(), "approvals.sqlite"), Report: func(_ context.Context, r approvals.Request) error { reports <- r; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close(context.Background())
	s.UseRecordApprovals(service, func() approvals.Origin { return approvals.Origin{Chat: "owner-chat"} })
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	var puts, deletes []RecordMutation
	for i := range 21 {
		key := fmt.Sprint(i)
		puts = append(puts, recordEdit("put-"+key, "put", "items", key, `{}`))
		deletes = append(deletes, recordEdit("del-"+key, "delete", "items", key, ""))
	}
	if _, err := s.WriteRecords(t.Context(), a.ID, puts); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"changes": deletes})
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, httptest.NewRequest("POST", "/v1/apps/"+a.ID+"/records", bytes.NewReader(body)))
	var pending RecordBatchResult
	err = json.Unmarshal(response.Body.Bytes(), &pending)
	if response.Code != 202 || err != nil || !pending.Pending || pending.Approval == nil {
		t.Fatal(response.Code, response.Body.String(), pending, err)
	}
	if pending.Approval.Chat != "owner-chat" {
		t.Fatal("HTTP approval did not use the trusted Host chat", pending.Approval.Chat)
	}
	forged, _ := json.Marshal(map[string]any{"changes": deletes, "chat": "model-selected"})
	forgedResponse := httptest.NewRecorder()
	s.Handler().ServeHTTP(forgedResponse, httptest.NewRequest("POST", "/v1/apps/"+a.ID+"/records", bytes.NewReader(forged)))
	if forgedResponse.Code != http.StatusBadRequest {
		t.Fatal("page selected an approval chat", forgedResponse.Code)
	}
	again, err := s.SubmitRecordBatch(t.Context(), a.ID, approvals.Origin{Chat: "chat"}, deletes)
	if err != nil || !again.Pending || again.Approval.ID != pending.Approval.ID {
		t.Fatal("retry made a second approval", again, err)
	}
	list, _ := s.ListRecords(t.Context(), a.ID, "items", RecordListOptions{})
	if len(list) != 21 {
		t.Fatal("changed before owner approval")
	}
	if _, err := service.Answer(pending.Approval.ID, pending.Approval.Hash, false); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-reports:
		if r.State != approvals.Refused {
			t.Fatal(r.State)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("refusal not reported")
	}
	list, _ = s.ListRecords(t.Context(), a.ID, "items", RecordListOptions{})
	if len(list) != 21 {
		t.Fatal("refused batch was applied")
	}
	if _, err := s.SubmitRecordBatch(t.Context(), a.ID, approvals.Origin{Chat: "chat"}, deletes); !errors.Is(err, ErrRecordApprovalRefused) {
		t.Fatal("refusal hidden on retry", err)
	}
	// A fresh, explicitly requested change has new mutation IDs.
	for i := range deletes {
		deletes[i].ChangeID += "-again"
	}
	pending, err = s.SubmitRecordBatch(t.Context(), a.ID, approvals.Origin{Chat: "chat"}, deletes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Answer(pending.Approval.ID, pending.Approval.Hash, true); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-reports:
		if r.State != approvals.Done {
			t.Fatal(r.State, r.Outcome)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("approved batch not executed")
	}
	list, _ = s.ListRecords(t.Context(), a.ID, "items", RecordListOptions{})
	if len(list) != 0 {
		t.Fatal("approved batch not applied")
	}
	finished, err := s.SubmitRecordBatch(t.Context(), a.ID, approvals.Origin{Chat: "chat"}, deletes)
	if err != nil || finished.Pending || len(finished.Results) != 21 || !finished.Results[0].Replayed {
		t.Fatal("completed batch asked again", finished, err)
	}
	// The approved writes still have normal durable retry receipts.
	results, err := s.WriteRecords(t.Context(), a.ID, deletes)
	if err != nil || len(results) != 21 || !results[0].Replayed {
		t.Fatal(results, err)
	}
}

func TestRecordHTTPApprovalCannotBeForged(t *testing.T) {
	s, _ := testStore(t)
	a, _ := s.Create(t.Context(), "A", "")
	body, _ := json.Marshal(map[string]any{"changes": []RecordMutation{}, "approved": true})
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/apps/"+a.ID+"/records", bytes.NewReader(body)))
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
}

func TestRecordHTTPBatchCanExceedTheRetiredJSONDocumentLimit(t *testing.T) {
	s, _ := testStore(t)
	app, _ := s.Create(t.Context(), "Notes", "")
	var batch []RecordMutation
	for i := range 16 {
		batch = append(batch, recordEdit(fmt.Sprint(i), "put", "notes", fmt.Sprint(i), `{"text":"`+strings.Repeat("x", MaxRecordBytes-32)+`"}`))
	}
	body, _ := json.Marshal(map[string]any{"changes": batch})
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, httptest.NewRequest("POST", "/v1/apps/"+app.ID+"/records", bytes.NewReader(body)))
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	records, err := s.ListRecords(t.Context(), app.ID, "notes", RecordListOptions{})
	if err != nil || len(records) != 16 {
		t.Fatal(len(records), err)
	}
}
