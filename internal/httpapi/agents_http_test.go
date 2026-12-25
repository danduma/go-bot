package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/harness/tools"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/cliagents/tasks"
)

func TestAStartSaysWhenAnAccountCanWorkAgain(t *testing.T) {
	resets := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, known := range []time.Time{resets, {}} {
		routes := NewAgentsHTTP(AgentsOptions{Accounts: &cliagents.Accounts{}, Tasks: &tasks.Service{},
			Start: func(context.Context, string, tools.AgentTask) (tasks.Started, error) {
				return tasks.Started{}, &cliagents.NoneUsable{Failure: &enginebridge.Error{Code: driver.QuotaUsedUp, Message: "The quota is used up."}, ResetsAt: known}
			}})
		out := httptest.NewRecorder()
		routes.ServeHTTP(out, httptest.NewRequest("POST", AgentsPath+"/tasks", strings.NewReader(`{"description":"Fix it","prompt":"Fix the bug."}`)))
		var body struct {
			Error    string    `json:"error"`
			ResetsAt time.Time `json:"resetsAt"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if out.Code != http.StatusConflict || body.Error != driver.QuotaUsedUp || !body.ResetsAt.Equal(known) || strings.Contains(out.Body.String(), "resetsAt") == known.IsZero() {
			t.Fatalf("%d %s; want a reset at %v", out.Code, out.Body, known)
		}
	}
}
