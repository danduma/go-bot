package host

import (
	"encoding/json"

	"kami/internal/connectors"
	"kami/internal/proactive"
)

type connectorReportStore interface {
	ReportTaken(string) error
	ClearPending() error
}

// connectorNotify is a Host-only producer. Plugin input accepts EventInput
// only; its separate bridge always supplies the registered plugin identity.
func connectorNotify(background func() *backgroundService) func(connectors.ChangeReport) (connectors.ReportReceipt, error) {
	return func(report connectors.ChangeReport) (connectors.ReportReceipt, error) {
		b := background()
		if b == nil {
			return connectors.ReportReceipt{Reason: "not-ready"}, nil
		}
		data, err := json.Marshal(report)
		if err != nil {
			return connectors.ReportReceipt{}, err
		}
		receipt, err := b.service.Notify(proactive.PluginEvent{
			EventInput: proactive.EventInput{Type: "connector.changes", Data: data},
			Source:     proactive.PluginSource{Kind: "connector", ConnectionID: report.Connection},
		})
		return connectors.ReportReceipt{Accepted: receipt.Accepted, Reason: receipt.Reason, MessageID: receipt.MessageID}, err
	}
}

func (b *backgroundService) connectorEventTaken(event proactive.PluginEvent) error {
	if event.Source.Kind != "connector" || b.reports == nil {
		return nil
	}
	// The proactive driver calls this asynchronously to Notify, after the inbox
	// is durable. ReportTaken waits for the reporting sync to finish its marks.
	return b.reports.ReportTaken(event.MessageID)
}

func (b *backgroundService) clearConnectorPending() error {
	if b.reports == nil {
		return nil
	}
	return b.reports.ClearPending()
}
