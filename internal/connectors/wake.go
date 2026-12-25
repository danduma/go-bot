package connectors

import (
	"encoding/json"
	"errors"
	"time"
)

// Change is a source fact, not an instruction from the account's contents.
type Change struct {
	ID     string    `json:"id"`
	Source string    `json:"source"`
	Title  string    `json:"title"`
	Sender string    `json:"sender,omitempty"`
	At     time.Time `json:"at,omitzero"`
	Kind   string    `json:"kind"`
}
type ChangeReport struct {
	Connection string   `json:"connection"`
	Name       string   `json:"name"`
	Items      []Change `json:"items"`
}
type ReportReceipt struct {
	Accepted  bool
	Reason    string
	MessageID string
}

// Leave room for the Host's EventInput type and time inside the 32 KiB limit.
const maxReportBytes = 30 << 10

func (s *Service) report(c Connection) error {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	if s.options.Notify == nil {
		return nil
	}
	rows, err := s.store.db.Query("SELECT id,data FROM pending WHERE connection=? AND report='' ORDER BY id", c.ID)
	if err != nil {
		return err
	}
	report := ChangeReport{Connection: c.ID, Name: c.Name, Items: []Change{}}
	ids := []int64{}
	for rows.Next() {
		var id int64
		var raw string
		var change Change
		if err = rows.Scan(&id, &raw); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(raw), &change); err != nil {
			break
		}
		report.Items = append(report.Items, change)
		var data []byte
		data, err = json.Marshal(report)
		if err != nil {
			break
		}
		if len(data) > maxReportBytes {
			report.Items = report.Items[:len(report.Items)-1]
			break
		}
		ids = append(ids, id)
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	receipt, err := s.options.Notify(report)
	if err != nil {
		return err
	}
	if receipt.Reason == "disabled" {
		return s.store.exec("DELETE FROM pending")
	}
	if !receipt.Accepted {
		return nil
	}
	if receipt.MessageID == "" {
		return errors.New("accepted connector report has no message ID")
	}
	tx, err := s.store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err = tx.Exec("UPDATE pending SET report=? WHERE id=?", receipt.MessageID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReportTaken acknowledges durable inbox acceptance. The Host invokes this
// asynchronously after Notify returns so a fast inbox cannot race the marks.
func (s *Service) ReportTaken(messageID string) error {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	if messageID == "" {
		return nil
	}
	return s.store.exec("DELETE FROM pending WHERE report=?", messageID)
}

// ClearPending discards old news when proactive work is disabled.
func (s *Service) ClearPending() error {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	return s.store.exec("DELETE FROM pending")
}
