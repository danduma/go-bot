package apps

import (
	"context"

	"kami/harness/clock"
	"kami/internal/modeldata"
)

// AskUsage is how much an App used Kami's model: calls, and tokens as the model's
// service reports them. It is not an amount of money.
type AskUsage struct {
	Calls        int64 `json:"calls"`
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
	TotalTokens  int64 `json:"totalTokens"`
}

type AskUsageReport struct {
	Last30Days AskUsage `json:"last30Days"`
	Total      AskUsage `json:"total"`
}

const askDay = "2006-01-02"

// countAsk adds one call to the App's row of today. An App that was deleted while the
// model answered has nothing left to add it to.
func (s *Store) countAsk(ctx context.Context, id string, used *modeldata.ModelUsage) error {
	if used == nil { // The service did not say.
		used = &modeldata.ModelUsage{}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ask_usage(app_id,day,calls,input_tokens,output_tokens,total_tokens)
 SELECT id,?,1,?,?,? FROM apps WHERE id=?
 ON CONFLICT(app_id,day) DO UPDATE SET calls=calls+1,input_tokens=input_tokens+excluded.input_tokens,output_tokens=output_tokens+excluded.output_tokens,total_tokens=total_tokens+excluded.total_tokens`,
		clock.Now().UTC().Format(askDay), used.InputTokens, used.OutputTokens, used.TotalTokens, id)
	return err
}

// AskUsage reads what an App has used, today included.
func (s *Store) AskUsage(ctx context.Context, id string) (AskUsageReport, error) {
	var report AskUsageReport
	if _, err := s.Get(ctx, id); err != nil {
		return report, err
	}
	sum := func(into *AskUsage, since string) error {
		return s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(calls),0),COALESCE(SUM(input_tokens),0),COALESCE(SUM(output_tokens),0),COALESCE(SUM(total_tokens),0)
 FROM ask_usage WHERE app_id=? AND day>=?`, id, since).Scan(&into.Calls, &into.InputTokens, &into.OutputTokens, &into.TotalTokens)
	}
	if err := sum(&report.Last30Days, clock.Now().UTC().AddDate(0, 0, -29).Format(askDay)); err != nil {
		return report, err
	}
	err := sum(&report.Total, "")
	return report, err
}
