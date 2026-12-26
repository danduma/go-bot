package host

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"math"
	"slices"

	"kami/internal/modelsettings"
)

// modelScores are measurements of real models on the talks in sim/cases/chat. The file is
// written from sim/kamisim/front.py and holds nothing that was not measured: while it has no
// row for a model of the account, chats and checks use the model that is set up.
//
//go:embed model_scores.json
var savedModelScores []byte

type modelScores struct {
	Front   []frontScore   `json:"front"`
	Checker []checkerScore `json:"checker"`
}

type scoredModel struct {
	Model  string `json:"model"`
	Effort string `json:"effort"` // empty for the endpoint's own
}

// frontScore is how a model did at answering.
type frontScore struct {
	scoredModel
	Claims      int       `json:"claims"`
	Wrong       int       `json:"wrong"`
	FirstTextMS []float64 `json:"firstTextMs"`
}

// checkerScore is how a model did at finding planted mistakes, and at leaving the same
// answers alone when they are right.
type checkerScore struct {
	scoredModel
	Planted int `json:"planted"`
	Caught  int `json:"caught"`
	Right   int `json:"right"`
	Silent  int `json:"silent"`
}

func measuredModels() modelScores {
	var scores modelScores
	if err := json.Unmarshal(savedModelScores, &scores); err != nil {
		panic(err) // Part of the program.
	}
	return scores
}

// front takes the fastest to its first text of the models that get no more claims wrong than
// the best one, beyond ordinary variation.
func (s modelScores) front(models []string) (scoredModel, bool) {
	rows := slices.DeleteFunc(slices.Clone(s.Front), func(r frontScore) bool {
		return r.Claims == 0 || len(r.FirstTextMS) == 0 || !slices.Contains(models, r.Model)
	})
	if len(rows) == 0 {
		return scoredModel{}, false
	}
	best := slices.MinFunc(rows, func(a, b frontScore) int { return cmp.Compare(a.rate(), b.rate()) })
	rows = slices.DeleteFunc(rows, func(r frontScore) bool { return r.worseThan(best) })
	return slices.MinFunc(rows, func(a, b frontScore) int { return cmp.Compare(median(a.FirstTextMS), median(b.FirstTextMS)) }).scoredModel, true
}

func (r frontScore) rate() float64 { return float64(r.Wrong) / float64(r.Claims) }

// worseThan compares two rates of mistakes at 95%, as for one and the same rate behind both.
func (r frontScore) worseThan(best frontScore) bool {
	n, m := float64(r.Claims), float64(best.Claims)
	both := float64(r.Wrong+best.Wrong) / (n + m)
	return r.rate()-best.rate() > 1.96*math.Sqrt(both*(1-both)*(1/n+1/m))
}

// checker takes the most accurate one, and of equals the one that catches more.
func (s modelScores) checker(models []string) (scoredModel, bool) {
	rows := slices.DeleteFunc(slices.Clone(s.Checker), func(r checkerScore) bool {
		return r.Planted == 0 || r.Right == 0 || !slices.Contains(models, r.Model)
	})
	if len(rows) == 0 {
		return scoredModel{}, false
	}
	return slices.MaxFunc(rows, func(a, b checkerScore) int {
		if order := cmp.Compare(a.accuracy(), b.accuracy()); order != 0 {
			return order
		}
		return cmp.Compare(float64(a.Caught)/float64(a.Planted), float64(b.Caught)/float64(b.Planted))
	}).scoredModel, true
}

func (r checkerScore) accuracy() float64 {
	return float64(r.Caught+r.Silent) / float64(r.Planted+r.Right)
}

func median(values []float64) float64 {
	sorted := slices.Sorted(slices.Values(values))
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}

// frontChoice is the model of a chat for which nobody has chosen one.
func (m *hostModels) frontChoice(catalog modelsettings.Catalog) modelsettings.Selection {
	choice := catalog.Default()
	if measured, ok := m.scores.front(catalog.Endpoints[choice.EndpointID].Models); ok {
		choice.ModelID, choice.ReasoningEffort = measured.Model, measured.Effort
	}
	return choice
}

// checkerChoice is who checks an answer of the chat. It is asked at the chat's own endpoint,
// since that is where the owner lets the conversation go.
func (m *hostModels) checkerChoice(chat string) modelsettings.Selection {
	choice, exists := m.snapshot.Sessions[chat]
	if !exists {
		choice = m.frontChoice(m.snapshot.Catalog)
	}
	if measured, ok := m.scores.checker(m.snapshot.Catalog.Endpoints[choice.EndpointID].Models); ok {
		choice.ModelID, choice.ReasoningEffort = measured.Model, measured.Effort
	}
	return choice
}
