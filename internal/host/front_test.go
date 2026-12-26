package host

import (
	"testing"

	"github.com/google/uuid"

	"kami/internal/modelsettings"
)

func frontRow(model string, wrong, claims int, ms ...float64) frontScore {
	return frontScore{scoredModel: scoredModel{Model: model}, Claims: claims, Wrong: wrong, FirstTextMS: ms}
}

func TestTheFrontIsTheFastestOfTheAccurate(t *testing.T) {
	all := []string{"exact", "quick", "sloppy", "slow"}
	for _, test := range []struct {
		name string
		rows []frontScore
		want string
	}{
		{"clearly more mistakes", []frontScore{frontRow("exact", 4, 200, 900), frontRow("sloppy", 40, 200, 100)}, "exact"},
		{"no more than ordinary variation", []frontScore{frontRow("exact", 4, 200, 900), frontRow("quick", 7, 200, 300), frontRow("sloppy", 40, 200, 100)}, "quick"},
		{"no mistakes at all", []frontScore{frontRow("exact", 0, 50, 900), frontRow("quick", 0, 50, 300)}, "quick"},
		{"one slow start does not count", []frontScore{frontRow("slow", 0, 50, 500, 510, 520), frontRow("quick", 0, 50, 300, 310, 9000)}, "quick"},
		{"nothing measured", nil, ""},
		{"another account's model", []frontScore{frontRow("elsewhere", 0, 50, 1)}, ""},
		{"no first text measured", []frontScore{frontRow("quick", 0, 50)}, ""},
	} {
		if got, ok := (modelScores{Front: test.rows}).front(all); got.Model != test.want || ok != (test.want != "") {
			t.Errorf("%s: %+v %v", test.name, got, ok)
		}
	}
}

func TestTheCheckerIsTheMostAccurate(t *testing.T) {
	row := func(model string, caught, silent int) checkerScore {
		return checkerScore{scoredModel: scoredModel{Model: model}, Planted: 100, Caught: caught, Right: 100, Silent: silent}
	}
	scores := modelScores{Checker: []checkerScore{row("nags", 100, 40), row("sleeps", 0, 100), row("exact", 90, 95), row("equal", 95, 90)}}
	if got, ok := scores.checker([]string{"nags", "sleeps", "exact"}); !ok || got.Model != "exact" {
		t.Fatalf("%+v", got)
	}
	if got, _ := scores.checker([]string{"exact", "equal"}); got.Model != "equal" {
		t.Fatalf("%+v catches fewer mistakes", got)
	}
}

// Without measurements every chat has the account's model, as before. With them only a chat
// for which nobody has chosen gets the measured one, and its choice is saved and can be seen.
func TestMeasurementsOnlyChooseWhereNobodyHas(t *testing.T) {
	account, _ := hostTestAccount(t)
	endpoint, chosen, first, second := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	if err := account.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		state.Catalog.DefaultEndpointID = endpoint
		state.Catalog.Endpoints = map[string]modelsettings.Endpoint{endpoint: {Name: "Test", APIKey: "local-test-key", BaseURL: "http://127.0.0.1:9", Protocol: modelsettings.Responses, ReasoningEffort: "high", Models: []string{"standard", "quick", "careful"}}}
		state.Sessions = map[string]modelsettings.Selection{chosen: {EndpointID: endpoint, ModelID: "standard"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	models := &hostModels{account: account, scores: measuredModels()}
	reserve := func(chat string) (string, string) {
		t.Helper()
		if err := models.reserve(chat); err != nil {
			t.Fatal(err)
		}
		models.refresh()
		route, err := models.route(chat)
		if err != nil {
			t.Fatal(err)
		}
		checker, err := models.checkerRoute(chat)
		if err != nil {
			t.Fatal(err)
		}
		return route.Route.Model + "/" + route.Route.ReasoningEffort, checker.Route.Model + "/" + checker.Route.ReasoningEffort
	}
	models.scores = modelScores{}
	if front, checker := reserve(first); front != "standard/high" || checker != "standard/high" {
		t.Fatalf("%s %s", front, checker)
	}
	models.scores = modelScores{
		Front:   []frontScore{{scoredModel: scoredModel{Model: "quick", Effort: "low"}, Claims: 50, FirstTextMS: []float64{200}}},
		Checker: []checkerScore{{scoredModel: scoredModel{Model: "careful"}, Planted: 10, Caught: 9, Right: 10, Silent: 10}},
	}
	for chat, want := range map[string]string{chosen: "standard/high", first: "standard/high", second: "quick/low"} {
		if front, checker := reserve(chat); front != want || checker != "careful/high" {
			t.Errorf("%s %s, not %s", front, checker, want)
		}
	}
	if got := account.ModelSnapshot().Sessions[second]; got.ModelID != "quick" || got.ReasoningEffort != "low" {
		t.Fatalf("%+v", got)
	}
}
