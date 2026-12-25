package host

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"kami/internal/connectors"
	"kami/internal/proactive"
)

func connectorReport() connectors.ChangeReport {
	return connectors.ChangeReport{Connection: "synthetic-google", Name: "Synthetic Google", Items: []connectors.Change{{ID: "meeting-1", Source: "calendar", Title: "Cancelled review", Kind: "removed"}}}
}

func openConnectorReports(t *testing.T) (*connectors.Service, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "connectors.sqlite")
	service, err := connectors.Open(t.Context(), connectors.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return service, db
}

func pendingReports(t *testing.T, db *sql.DB) int {
	t.Helper()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM pending").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestConnectorBridgeReceiptAndRefusals(t *testing.T) {
	var b *backgroundService
	notify := connectorNotify(func() *backgroundService { return b })
	if receipt, err := notify(connectorReport()); err != nil || receipt.Reason != "not-ready" {
		t.Fatalf("cold Host: %+v %v", receipt, err)
	}
	// No driver or model is needed to offer a report to the in-memory queue.
	root := t.TempDir()
	var err error
	b, err = newBackgroundService(root, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if receipt, err := notify(connectorReport()); err != nil || receipt.Reason != "disabled" {
		t.Fatalf("disabled: %+v %v", receipt, err)
	}
	if err := b.service.Configure(true, ""); err != nil {
		t.Fatal(err)
	}
	if receipt, err := notify(connectorReport()); err != nil || receipt.Reason != "not-ready" {
		t.Fatalf("no main chat: %+v %v", receipt, err)
	}
	if err := b.service.Configure(true, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	for range 64 {
		if receipt, err := notify(connectorReport()); err != nil || !receipt.Accepted || receipt.MessageID == "" {
			t.Fatalf("accepted: %+v %v", receipt, err)
		}
	}
	if receipt, err := notify(connectorReport()); err != nil || receipt.Reason != "queue-full" {
		t.Fatalf("full queue: %+v %v", receipt, err)
	}
}

func TestConnectorBridgeDurableInboxAcknowledgesOnlyItsReport(t *testing.T) {
	reports, db := openConnectorReports(t)
	requests := make(chan string, 4)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- string(body)
		backgroundResponse(w, backgroundText("Reviewed connected account news."))
	}))
	defer backend.Close()
	main := uuid.NewString()
	f := newBackgroundFixture(t, t.TempDir(), main, backend.URL)
	f.b.reports = reports
	if err := f.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool { return f.b.service.Snapshot().CompletedTurn == 1 })
	<-requests
	// Keep these rows until the driver accepts the report into its real inbox.
	// The connector report lock normally covers this marking transaction.
	// Here the callback is paused by SQLite's write lock to test that boundary.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO pending(connection,data) VALUES(?,?)", connectorReport().Connection, `{}`); err != nil {
		t.Fatal(err)
	}
	notify := connectorNotify(func() *backgroundService { return f.b })
	receipt, err := notify(connectorReport())
	if err != nil || !receipt.Accepted || receipt.MessageID == "" {
		t.Fatalf("receipt: %+v %v", receipt, err)
	}
	if _, err := tx.Exec("UPDATE pending SET report=?", receipt.MessageID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO pending(connection,data) VALUES(?,?)", connectorReport().Connection, `{}`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool {
		return f.b.service.Snapshot().CompletedTurn == 2 || f.b.service.Snapshot().LastError != ""
	})
	if state := f.b.service.Snapshot(); state.CompletedTurn != 2 {
		t.Fatalf("connector run failed: %+v", state)
	}
	if pendingReports(t, db) != 1 {
		t.Fatal("acknowledgment removed a later change or left its own report")
	}
	request := <-requests
	if !strings.Contains(request, "Cancelled review") || !strings.Contains(request, "News from a connected account") || !strings.Contains(request, "Synthetic Google") {
		t.Fatal("connection news or introduction missing from model input")
	}
	artifact, err := f.b.artifact(f.ctx, f.b.service.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range artifact.Events {
		if event.Type != "user/message" {
			continue
		}
		var message struct {
			ID     string
			Source proactive.PluginSource
		}
		if json.Unmarshal(event.Data, &message) == nil && message.ID == receipt.MessageID {
			count++
			if message.Source.Kind != "connector" || message.Source.ConnectionID != connectorReport().Connection {
				t.Fatal("durable message lost Host connector provenance")
			}
		}
	}
	if count != 1 {
		t.Fatalf("durable connector messages=%d", count)
	}
}

func TestConnectorDisableClearsPendingBeforeMainIsReady(t *testing.T) {
	reports, db := openConnectorReports(t)
	b, err := newBackgroundService(t.TempDir(), nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.reports = reports
	if _, err := db.Exec("INSERT INTO pending(connection,data,report) VALUES('synthetic','{}','accepted'),('synthetic','{}','')"); err != nil {
		t.Fatal(err)
	}
	b.settings.Store(&backgroundSettings{Enabled: false})
	if err := b.mainReady(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if pendingReports(t, db) != 0 {
		t.Fatal("disabled Host retained old news while main chat was cold")
	}
}

func TestConnectorAcceptedBeforeRunRetriesOnceAfterRestart(t *testing.T) {
	requests := make(chan string, 4)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- string(body)
		backgroundResponse(w, backgroundText("Reviewed news."))
	}))
	defer backend.Close()
	root, main := t.TempDir(), uuid.NewString()
	f := newBackgroundFixture(t, root, main, backend.URL)
	if err := f.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool { return f.b.service.Snapshot().CompletedTurn == 1 })
	<-requests
	// Stop the driver so acceptance cannot reach the inbox before the simulated
	// crash. Notify is intentionally memory-only and still accepts the report.
	f.close(t)
	receipt, err := connectorNotify(func() *backgroundService { return f.b })(connectorReport())
	if err != nil || !receipt.Accepted {
		t.Fatalf("acceptance: %+v %v", receipt, err)
	}
	path := filepath.Join(root, "connectors.sqlite")
	reports, err := connectors.Open(t.Context(), connectors.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw, err := json.Marshal(connectorReport().Items[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO pending(connection,data,report) VALUES(?,?,?)", connectorReport().Connection, string(raw), receipt.MessageID); err != nil {
		t.Fatal(err)
	}
	if err := reports.Close(); err != nil {
		t.Fatal(err)
	}
	reports, err = connectors.Open(t.Context(), connectors.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer reports.Close()
	var mark string
	report := connectorReport()
	var change connectors.Change
	var data string
	if err := db.QueryRow("SELECT data,report FROM pending").Scan(&data, &mark); err != nil {
		t.Fatal(err)
	}
	if mark != "" || json.Unmarshal([]byte(data), &change) != nil {
		t.Fatal("startup did not preserve and unmark the untaken report")
	}
	report.Items = []connectors.Change{change}
	restarted := newBackgroundFixture(t, root, main, backend.URL)
	defer restarted.close(t)
	restarted.b.reports = reports
	if err := restarted.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE pending SET report=''"); err != nil {
		t.Fatal(err)
	}
	if receipt, err := connectorNotify(func() *backgroundService { return restarted.b })(report); err != nil || !receipt.Accepted {
		t.Fatalf("retry: %+v %v", receipt, err)
	} else if _, err := tx.Exec("UPDATE pending SET report=?", receipt.MessageID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool {
		return restarted.b.service.Snapshot().CompletedTurn == 2 || restarted.b.service.Snapshot().LastError != ""
	})
	if state := restarted.b.service.Snapshot(); state.CompletedTurn != 2 {
		t.Fatalf("restart run failed: %+v", state)
	}
	<-requests
	if pendingReports(t, db) != 0 {
		t.Fatal("retried report not acknowledged")
	}
	// Stop and join the driver so the request count includes its complete work.
	restarted.close(t)
	select {
	case request := <-requests:
		t.Fatalf("duplicate restart run: %.100s", request)
	default:
	}
}
