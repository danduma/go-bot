package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/internal/approvals"
	"kami/internal/apps"
)

func TestAppToolRecordDeleteApproval(t *testing.T) {
	for _, test := range []struct {
		name    string
		deletes int
		allow   bool
	}{
		{name: "20 deletes proceed", deletes: 20},
		{name: "21 deletes wait for approval", deletes: 21, allow: true},
		{name: "21 deletes refused", deletes: 21},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			store, err := apps.Open(filepath.Join(root, "apps.sqlite"), filepath.Join(root, "projects"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := store.Close(); err != nil {
					t.Error(err)
				}
			})
			reports := make(chan approvals.Request, 4)
			service, err := approvals.Open(approvals.Options{
				Path: filepath.Join(root, "approvals.sqlite"),
				Report: func(_ context.Context, request approvals.Request) error {
					reports <- request
					return nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			// Close the approval worker before the records store it writes to.
			t.Cleanup(func() {
				if err := service.Close(context.Background()); err != nil {
					t.Error(err)
				}
			})
			store.UseRecordApprovals(service, nil)
			if err := service.Start(); err != nil {
				t.Fatal(err)
			}
			origin := approvals.Origin{Chat: "synthetic-owner-chat", Task: "synthetic-app-task"}
			tool := appTool{store: store, origin: func() approvals.Origin { return origin }}
			raw, err := tool.Execute(t.Context(), json.RawMessage(`{"operation":"create","title":"Synthetic notes"}`))
			if err != nil {
				t.Fatal(err)
			}
			var app apps.App
			if err := json.Unmarshal([]byte(raw), &app); err != nil || app.ID == "" {
				t.Fatalf("create: %s, %v", raw, err)
			}
			write := func(changes []apps.RecordMutation) (apps.RecordBatchResult, error) {
				t.Helper()
				args, err := json.Marshal(appArgs{Operation: "write", ID: app.ID, Changes: changes})
				if err != nil {
					t.Fatal(err)
				}
				raw, err := tool.Execute(t.Context(), args)
				var result apps.RecordBatchResult
				if err == nil {
					err = json.Unmarshal([]byte(raw), &result)
				}
				return result, err
			}
			var puts, deletes []apps.RecordMutation
			// The last record is outside every delete batch and must stay intact.
			for i := range 22 {
				id := fmt.Sprint(i)
				puts = append(puts, apps.RecordMutation{ChangeID: "put-" + id, Operation: "put", Collection: "notes", ID: id, Value: json.RawMessage(`{"text":"keep me"}`)})
				if i < test.deletes {
					deletes = append(deletes, apps.RecordMutation{ChangeID: "delete-" + id, Operation: "delete", Collection: "notes", ID: id})
				}
			}
			seed, err := write(puts)
			if err != nil || seed.Pending || len(seed.Results) != len(puts) {
				t.Fatalf("seed: %+v, %v", seed, err)
			}
			snapshot := func() []apps.Record {
				t.Helper()
				var records []apps.Record
				for _, put := range puts {
					record, err := store.GetRecord(t.Context(), app.ID, put.Collection, put.ID)
					// GetRecord hides tombstones from app readers.
					if errors.Is(err, apps.ErrNotFound) {
						record = apps.Record{Collection: put.Collection, ID: put.ID, Deleted: true}
						err = nil
					}
					if err != nil {
						t.Fatal(err)
					}
					records = append(records, record)
				}
				return records
			}
			before := snapshot()
			unchanged := func() {
				t.Helper()
				if after := snapshot(); !reflect.DeepEqual(after, before) {
					t.Fatalf("unapproved batch changed records: before=%+v after=%+v", before, after)
				}
				if position, err := store.RecordPosition(t.Context(), app.ID); err != nil || position != seed.Position {
					t.Fatalf("unapproved batch advanced position: %d, %v; want %d", position, err, seed.Position)
				}
			}
			result, err := write(deletes)
			if err != nil {
				t.Fatal(err)
			}
			if test.deletes > 20 {
				if !result.Pending || result.Approval == nil || len(result.Results) != 0 {
					t.Fatalf("large batch did not wait: %+v", result)
				}
				request := result.Approval
				if request.State != approvals.Waiting || !reflect.DeepEqual(request.Origin, origin) {
					t.Fatalf("approval state or destination: %+v", request)
				}
				unchanged()
				again, err := write(deletes)
				if err != nil || !again.Pending || again.Approval == nil || again.Approval.ID != request.ID {
					t.Fatalf("pending retry: %+v, %v", again, err)
				}
				waiting, err := service.WaitingIn(origin.Chat)
				if err != nil || len(waiting) != 1 || waiting[0].ID != request.ID {
					t.Fatalf("waiting approvals: %+v, %v", waiting, err)
				}
				unchanged()
				// This is the owner's button, outside the app tool.
				if _, err := service.Answer(request.ID, request.Hash, test.allow); err != nil {
					t.Fatal(err)
				}
				timer := clock.NewTimer(3 * time.Second)
				defer timer.Stop()
				select {
				case report := <-reports:
					want := approvals.Refused
					if test.allow {
						want = approvals.Done
					}
					if report.ID != request.ID || report.State != want || report.AnsweredBy != approvals.ByButton || !reflect.DeepEqual(report.Origin, origin) {
						t.Fatalf("owner outcome: %+v; want %s", report, want)
					}
				case <-timer.C:
					t.Fatal("owner outcome was not reported")
				}
				result, err = write(deletes)
				if !test.allow {
					if !errors.Is(err, apps.ErrRecordApprovalRefused) {
						t.Fatalf("refusal hidden on tool retry: %+v, %v", result, err)
					}
					unchanged()
				}
			}
			if test.deletes <= 20 || test.allow {
				if err != nil || result.Pending || result.Approval != nil || len(result.Results) != test.deletes || result.Position != seed.Position+int64(test.deletes) {
					t.Fatalf("completed batch: %+v, %v", result, err)
				}
				after := snapshot()
				for i, record := range after {
					if i < test.deletes {
						if !record.Deleted {
							t.Errorf("approved record %s was not deleted", record.ID)
						}
					} else if !reflect.DeepEqual(record, before[i]) {
						t.Errorf("record outside batch changed: %+v", record)
					}
				}
				again, err := write(deletes)
				if err != nil || again.Pending || len(again.Results) != test.deletes || again.Position != result.Position {
					t.Fatalf("completed retry: %+v, %v", again, err)
				}
				for _, receipt := range again.Results {
					if !receipt.Replayed {
						t.Errorf("delete applied again: %+v", receipt)
					}
				}
				if !reflect.DeepEqual(snapshot(), after) {
					t.Fatal("completed retry changed records")
				}
			}
			if waiting, err := service.Waiting(); err != nil || len(waiting) != 0 {
				t.Fatalf("unexpected waiting approvals after completion: %+v, %v", waiting, err)
			}
		})
	}
}
