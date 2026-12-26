package apps

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"kami/harness/agent"
	"kami/internal/modeldata"
)

// scriptedAsk is a model that gives prepared answers, one per call.
type scriptedAsk struct {
	answers []modeldata.AssistantMessage
	fail    error
	prompts []string
	tools   []agent.ToolSpec
	during  func()
}

func (m *scriptedAsk) Complete(_ context.Context, messages []agent.Message, tools []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	m.prompts = append(m.prompts, messages[len(messages)-1].Content)
	m.tools = tools
	if m.during != nil {
		m.during()
	}
	var answer modeldata.AssistantMessage
	if len(m.answers) > 0 {
		answer, m.answers = m.answers[0], m.answers[1:]
	}
	return answer, m.fail
}

func askAnswer(arguments string, in, out int64) modeldata.AssistantMessage {
	return modeldata.AssistantMessage{ToolCalls: []modeldata.ToolRequest{{ID: "call", Name: askToolName, Arguments: arguments}},
		Usage: &modeldata.ModelUsage{InputTokens: in, OutputTokens: out, TotalTokens: in + out}}
}

func askService(s *Store, model *scriptedAsk) *AskService {
	return NewAskService(s, AskOptions{Allow: grantedTo(s, func(g Grants) bool { return g.AllowAsk }), Model: func(context.Context) (agent.TurnModel, error) {
		return agent.TurnModel{Model: model, Route: agent.ModelRoute{Provider: "test", Model: "scripted"}}, nil
	}})
}

const mealSchema = `{"type":"object","properties":{"meal":{"type":"string"},"minutes":{"type":"integer"}},"required":["meal","minutes"]}`

func TestAskGivesDataInTheShapeOfTheApp(t *testing.T) {
	for name, test := range map[string]struct {
		schema, arguments, value string
	}{
		"object":      {mealSchema, `{"meal":"Soup","minutes":20}`, `{"meal":"Soup","minutes":20}`},
		"list":        {`{"type":"array","items":{"type":"string"}}`, `{"value":["a","b"]}`, `["a","b"]`},
		"null":        {`{"type":["string","null"]}`, `{"value":null}`, `null`},
		"choice":      {`{"enum":["yes","no"]}`, `{"value":"no"}`, `"no"`},
		"big number":  {`{"type":"integer"}`, `{"value":12345678901234567890}`, `12345678901234567890`},
		"definitions": {`{"type":"array","items":{"$ref":"#/$defs/day"},"$defs":{"day":{"type":"string"}}}`, `{"value":["Mon"]}`, `["Mon"]`},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			app := newTestApp(t, s)
			model := &scriptedAsk{answers: []modeldata.AssistantMessage{askAnswer(test.arguments, 10, 5)}}
			result, err := askService(s, model).Ask(t.Context(), app.ID, AskRequest{Prompt: "Plan dinner", Schema: json.RawMessage(test.schema)})
			if err != nil || string(result.Value) != test.value || result.Usage == nil || result.Usage.TotalTokens != 15 {
				t.Fatalf("%s %+v %v", result.Value, result.Usage, err)
			}
			if len(model.prompts) != 1 || model.prompts[0] != "Plan dinner" {
				t.Fatal(model.prompts)
			}
			// Services accept only an object, and references have to work inside it.
			var parameters struct {
				Type string         `json:"type"`
				Defs map[string]any `json:"$defs"`
			}
			if len(model.tools) != 1 || json.Unmarshal(model.tools[0].Parameters, &parameters) != nil || parameters.Type != "object" ||
				strings.Contains(test.schema, "$defs") != (parameters.Defs != nil) {
				t.Fatalf("%+v", model.tools)
			}
		})
	}
}

func TestAskSaysWhatWasWrongAndCountsBothCalls(t *testing.T) {
	s, _ := testStore(t)
	app, other := newTestApp(t, s), newTestApp(t, s)
	model := &scriptedAsk{answers: []modeldata.AssistantMessage{askAnswer(`{"meal":"Soup","minutes":"soon"}`, 100, 10), askAnswer(`{"meal":"Soup","minutes":20}`, 120, 12)}}
	ask := askService(s, model)
	in := AskRequest{Prompt: "Plan dinner", Schema: json.RawMessage(mealSchema)}
	result, err := ask.Ask(t.Context(), app.ID, in)
	if err != nil || string(result.Value) != `{"meal":"Soup","minutes":20}` || result.Usage.TotalTokens != 242 {
		t.Fatalf("%s %+v %v", result.Value, result.Usage, err)
	}
	if len(model.prompts) != 2 || !strings.HasPrefix(model.prompts[1], "Plan dinner\n") || !strings.Contains(model.prompts[1], "minutes") {
		t.Fatal(model.prompts)
	}

	// Text, an unfinished answer and no more tries: an error, and the use still counts.
	model.answers = []modeldata.AssistantMessage{
		{Content: "Soup!", Usage: &modeldata.ModelUsage{InputTokens: 1, OutputTokens: 1, TotalTokens: 2}},
		{MaxTokens: true, Usage: &modeldata.ModelUsage{InputTokens: 1, OutputTokens: 1, TotalTokens: 2}},
	}
	if result, err := ask.Ask(t.Context(), app.ID, in); !errors.Is(err, ErrAskAnswer) || result.Value != nil {
		t.Fatalf("%+v %v", result, err)
	}
	report, err := s.AskUsage(t.Context(), app.ID)
	want := AskUsage{Calls: 4, InputTokens: 222, OutputTokens: 24, TotalTokens: 246}
	if err != nil || report != (AskUsageReport{Last30Days: want, Total: want}) {
		t.Fatalf("%+v %v", report, err)
	}
	if report, err := s.AskUsage(t.Context(), other.ID); err != nil || report != (AskUsageReport{}) {
		t.Fatalf("another App: %+v %v", report, err)
	}
}

func TestAskUsesNoModelForWhatItCannotAnswer(t *testing.T) {
	s, _ := testStore(t)
	app := newTestApp(t, s)
	model := &scriptedAsk{}
	ask := askService(s, model)
	for body, want := range map[string]int{
		`{"prompt":" ","schema":{"type":"object"}}`:                                   400,
		`{"prompt":"Plan"}`:                                                           400,
		`{"prompt":"Plan","schema":null}`:                                             400,
		`{"prompt":"Plan","schema":"object"}`:                                         400,
		`{"prompt":"Plan","schema":{"type":"meal"}}`:                                  400,
		`{"prompt":"Plan","schema":{"$ref":"https://schemas.example/meal.json"}}`:     400,
		`{"prompt":"Plan","schema":{"type":"object"},"market":false,"app":"another"}`: 400,
	} {
		w := httptest.NewRecorder()
		ask.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/apps/"+app.ID+"/ask", strings.NewReader(body)))
		if w.Code != want {
			t.Errorf("%s: HTTP %d %s", body, w.Code, w.Body)
		}
	}
	if len(model.prompts) != 0 {
		t.Fatal(model.prompts)
	}
}

func TestAskCountsWhatAFailedServiceReported(t *testing.T) {
	s, _ := testStore(t)
	app := newTestApp(t, s)
	in := AskRequest{Prompt: "Plan", Schema: json.RawMessage(mealSchema)}
	model := &scriptedAsk{fail: errors.New("synthetic failure with private details")}
	if _, err := askService(s, model).Ask(t.Context(), app.ID, in); err != ErrAskUnavailable {
		t.Fatal(err)
	}
	model.answers = []modeldata.AssistantMessage{{Usage: &modeldata.ModelUsage{InputTokens: 7, TotalTokens: 7}}}
	if _, err := askService(s, model).Ask(t.Context(), app.ID, in); err != ErrAskUnavailable {
		t.Fatal(err)
	}
	if report, err := s.AskUsage(t.Context(), app.ID); err != nil || report.Total != (AskUsage{Calls: 1, InputTokens: 7, TotalTokens: 7}) {
		t.Fatalf("%+v %v", report, err)
	}
}

func TestAskOfAMarketAppNeedsAGrant(t *testing.T) {
	s, _ := testStore(t)
	app := importApp(t, s, `{}`, nil)
	model := &scriptedAsk{answers: []modeldata.AssistantMessage{askAnswer(`{"meal":"Soup","minutes":20}`, 3, 4)}}
	ask := func() error {
		_, err := askService(s, model).Ask(t.Context(), app.ID, AskRequest{Prompt: "Plan", Schema: json.RawMessage(mealSchema)})
		return err
	}
	calls := func(want int64) {
		t.Helper()
		if report, err := s.AskUsage(t.Context(), app.ID); err != nil || report.Total.Calls != want || len(model.prompts) != int(want) {
			t.Fatalf("%+v %v, %d prompts", report, err, len(model.prompts))
		}
	}
	if err := ask(); !errors.Is(err, ErrAskRefused) {
		t.Fatal(err)
	}
	calls(0)
	allowGrants(t, s, app.ID, Grants{AllowAsk: true})
	if err := ask(); err != nil {
		t.Fatal(err)
	}
	calls(1)
	allowGrants(t, s, app.ID, Grants{})
	if err := ask(); !errors.Is(err, ErrAskRefused) {
		t.Fatal(err)
	}
	calls(1)
}

func TestAskUseSurvivesARestartAndGoesWithItsApp(t *testing.T) {
	root := t.TempDir()
	open := func() *Store {
		s, err := Open(filepath.Join(root, "apps.sqlite"), filepath.Join(root, "projects"))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	app := newTestApp(t, s)
	in := AskRequest{Prompt: "Plan", Schema: json.RawMessage(mealSchema)}

	// The page closes while the model answers. The use counts all the same.
	page, leave := context.WithCancel(t.Context())
	model := &scriptedAsk{answers: []modeldata.AssistantMessage{askAnswer(`{"meal":"Soup","minutes":20}`, 3, 4)}, during: leave}
	if _, err := askService(s, model).Ask(page, app.ID, in); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	if report, err := s.AskUsage(t.Context(), app.ID); err != nil || report.Total != (AskUsage{Calls: 1, InputTokens: 3, OutputTokens: 4, TotalTokens: 7}) {
		t.Fatalf("%+v %v", report, err)
	}

	// The App is deleted while the model answers.
	model = &scriptedAsk{answers: []modeldata.AssistantMessage{askAnswer(`{"meal":"Soup","minutes":20}`, 3, 4)}, during: func() {
		if err := s.Delete(t.Context(), app.ID); err != nil {
			t.Error(err)
		}
	}}
	if _, err := askService(s, model).Ask(t.Context(), app.ID, in); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ask_usage`).Scan(&rows); err != nil || rows != 0 {
		t.Fatal(rows, err)
	}
	if _, err := s.AskUsage(t.Context(), app.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
