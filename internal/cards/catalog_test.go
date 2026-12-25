package cards

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

type example struct {
	Name      string
	Arguments json.RawMessage
	Card      json.RawMessage
}

// The clients' own reader checks the same file, in frontend/tests/hostCards.test.ts.
func examples(t *testing.T) (saved, refused []example) {
	t.Helper()
	data, err := os.ReadFile("testdata/cards.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Saved, Refused []example }
	if err := json.Unmarshal(data, &file); err != nil || len(file.Saved) == 0 || len(file.Refused) == 0 {
		t.Fatalf("examples: %v", err)
	}
	return file.Saved, file.Refused
}

func TestACardKeepsOnlyWhatItsComponentShows(t *testing.T) {
	saved, _ := examples(t)
	for _, test := range saved {
		t.Run(test.Name, func(t *testing.T) {
			card, err := New(test.Arguments)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(card)
			if err != nil {
				t.Fatal(err)
			}
			var got, want any
			if json.Unmarshal(raw, &got) != nil || json.Unmarshal(test.Card, &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %s, want %s", raw, test.Card)
			}
			if !Saved(raw) {
				t.Fatalf("a saved card is not recognised: %s", raw)
			}
		})
	}
}

func TestACardThatClientsCannotShowIsRefused(t *testing.T) {
	_, refused := examples(t)
	for _, test := range refused {
		t.Run(test.Name, func(t *testing.T) {
			if card, err := New(test.Arguments); err == nil {
				t.Fatalf("accepted %v", card)
			}
		})
	}
	if _, err := New(json.RawMessage(`{"component":"Schedule","text":"a","scheduleId":"s1"}{}`)); err == nil {
		t.Fatal("accepted two objects")
	}
}

func TestSavedNeedsTheCardFrame(t *testing.T) {
	for _, raw := range []string{``, `null`, `[]`, `"card"`, `{}`, `{"component":"Choice","text":"a"}`, `{"version":1,"text":"a"}`, `{"version":1,"component":"Choice","text":" "}`} {
		if Saved(json.RawMessage(raw)) {
			t.Errorf("recognised %s", raw)
		}
	}
	// A later Host may have saved it. The client shows its text.
	if !Saved(json.RawMessage(`{"version":2,"component":"Tracks","text":"Two songs"}`)) {
		t.Error("a later card lost its text")
	}
}

func TestParametersOfferEveryComponentAndField(t *testing.T) {
	var spec struct {
		Type       string
		Required   []string
		Properties map[string]struct {
			Enum []string
		}
	}
	if err := json.Unmarshal(Parameters(), &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Type != "object" || !slices.Equal(spec.Required, []string{"component", "text"}) ||
		!slices.Equal(spec.Properties["component"].Enum, []string{"Choice", "Days", "Schedule", "Connect"}) {
		t.Fatalf("parameters: %s", Parameters())
	}
	for _, field := range []string{"text", "title", "multiple", "options", "timeZone", "days", "scheduleId", "service", "reason"} {
		if _, ok := spec.Properties[field]; !ok {
			t.Errorf("no field %s", field)
		}
	}
	if string(Parameters()) != string(Parameters()) {
		t.Error("parameters change between calls, which would break prompt caching")
	}
}
