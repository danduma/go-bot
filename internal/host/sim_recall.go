//go:build sim

package host

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"kami/harness/recall"
)

// simChecker is "on" for a run that also measures the checker. Otherwise a simulation pays
// for no answers but those it asked for.
const simChecker = "KAMI_SIM_CHECKER"

func (s *simulation) checks() bool { return s == nil || os.Getenv(simChecker) == "on" }

func (s *simulation) recallPolicy() string {
	if s == nil {
		return "folder"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.policy == "" {
		return "folder"
	}
	return s.policy
}
func (s *simulation) loadRecallPolicy() error {
	raw, err := os.ReadFile(filepath.Join(s.where.data, "recall-policy.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved struct {
		Policy string              `json:"policy"`
		Oracle map[string][]string `json:"oracle"`
	}
	if err = json.Unmarshal(raw, &saved); err != nil {
		return err
	}
	s.policy, s.oracle = saved.Policy, saved.Oracle
	if !recall.ValidPolicy(s.policy) {
		return errors.New("unknown saved recall policy")
	}
	return nil
}
func (s *simulation) policyHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		settingsJSON(w, 200, map[string]string{"policy": s.recallPolicy()})
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var input struct {
		Policy string              `json:"policy"`
		Oracle map[string][]string `json:"oracle,omitempty"`
	}
	if !simInput(w, r, &input) {
		return
	}
	if !recall.ValidPolicy(input.Policy) {
		simFailure(w, 400, "unknown recall policy")
		return
	}
	raw, _ := json.Marshal(input)
	name := filepath.Join(s.where.data, "recall-policy.json")
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.WriteFile(name+".next", raw, 0600)
	if err == nil {
		err = os.Rename(name+".next", name)
	}
	if err != nil {
		simFailure(w, 500, err.Error())
		return
	}
	s.policy = input.Policy
	s.oracle = input.Oracle
	settingsJSON(w, 200, input)
}

func (s *simulation) recallTurn(id string, turn recall.Turn) recall.Turn {
	if s == nil {
		return turn
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	turn.Oracle = append([]string(nil), s.oracle[id]...)
	return turn
}
