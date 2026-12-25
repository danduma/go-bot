package driver

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// agyUsage is what `agy usage --json` says of an account. Its groups are kinds of models,
// each with limits of its own. Some versions put it into an envelope and write the names
// of the fields in the other way.
type agyUsage struct {
	Email     string
	Plan      string
	ProjectID string `json:"project_id"`
	Groups    []struct {
		Name, DisplayName string
		Disabled          bool
		Buckets           []struct {
			ID, BucketID, Window string
			Disabled             bool
			Remaining            *float64 `json:"remaining_fraction"`
			RemainingOther       *float64 `json:"remainingFraction"`
			ResetTime            agyTime  `json:"reset_time"`
			ResetTimeOther       agyTime  `json:"resetTime"`
		}
	}
}

// agyTime is a text, or seconds.
type agyTime struct{ time.Time }

func (t *agyTime) UnmarshalJSON(data []byte) error {
	var seconds float64
	if json.Unmarshal(data, &seconds) == nil {
		if seconds > 0 {
			t.Time = time.Unix(int64(seconds), 0).UTC()
		}
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	// Without a time that makes sense, the limit still counts.
	t.Time, _ = time.Parse(time.RFC3339, text)
	return nil
}

func readAgyUsage(ctx context.Context, env Environment) (agyUsage, error) {
	output, err := answerOf(ctx, env, "usage", "--json")
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "sign in") {
			return agyUsage{}, fail(SignInNeeded, "", err)
		}
		return agyUsage{}, err
	}
	return parseAgyUsage(output)
}

func parseAgyUsage(output []byte) (agyUsage, error) {
	var usage agyUsage
	var envelope struct {
		Command                 struct{ Data json.RawMessage }
		Data, Summary, Response json.RawMessage
	}
	err := json.Unmarshal(output, &envelope)
	if err == nil {
		for _, inner := range []json.RawMessage{envelope.Data, envelope.Summary, envelope.Response, envelope.Command.Data} {
			if len(inner) > 0 && string(inner) != "null" {
				output = inner
			}
		}
		err = json.Unmarshal(output, &usage)
	}
	if err != nil {
		return usage, fail(ProtocolError, "", fmt.Errorf("read the limits of Antigravity: %w", err))
	}
	return usage, nil
}

// quota counts the account as used up when no kind of model has anything left.
func (u agyUsage) quota() Quota {
	quota := Quota{Plan: u.Plan, CheckedAt: time.Now()}
	groups, full := 0, 0
	for _, group := range u.Groups {
		if group.Disabled {
			continue
		}
		counted, empty := false, false
		for _, bucket := range group.Buckets {
			left := cmp.Or(bucket.Remaining, bucket.RemainingOther)
			if bucket.Disabled || left == nil {
				continue
			}
			counted = true
			empty = empty || *left <= 0
			resets := bucket.ResetTime.Time
			if resets.IsZero() {
				resets = bucket.ResetTimeOther.Time
			}
			id := firstOf(bucket.ID, bucket.BucketID)
			name := firstOf(bucket.Window, id[strings.LastIndex(id, "-")+1:], "limit")
			quota.Windows = append(quota.Windows, Window{Name: strings.TrimSpace(name + " " + firstOf(group.Name, group.DisplayName)),
				UsedPercent: math.Round(1000*(1-min(max(*left, 0), 1))) / 10, ResetsAt: resets.UTC()})
		}
		if counted {
			groups++
		}
		if empty {
			full++
		}
	}
	slices.SortFunc(quota.Windows, func(a, b Window) int { return strings.Compare(a.Name, b.Name) })
	quota.Known = len(quota.Windows) > 0
	quota.Blocked = groups > 0 && full == groups
	return quota
}
