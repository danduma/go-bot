// Package cards defines the cards in a chat: the ones a model may show, and the
// drafts that only the Host makes.
//
// A model fills in the data of a card. The apps own its layout and what each button
// does, so no card can name an action, and none can approve anything.
package cards

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Version is that of the frame around every card. Apps show the text of a card
// with another version.
const Version = 1

//go:embed schemas/*.json
var schemas embed.FS

// Components a model may show, in the order in which it is told about them. The
// apps draw each one in frontend/src/chat/cards and mobile/src/cards.
var components = []string{"Choice", "Days", "Schedule", "Connect"}

type component struct {
	declaration map[string]any
	schema      *jsonschema.Schema
}

var catalog = load()

func load() map[string]component {
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	loaded := make(map[string]component, len(components))
	for _, name := range components {
		data, err := schemas.ReadFile("schemas/" + name + ".json")
		if err != nil {
			panic(err)
		}
		declaration, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			panic(fmt.Errorf("card %s: %w", name, err))
		}
		address := "card:///" + name + ".json"
		if err := compiler.AddResource(address, declaration); err != nil {
			panic(fmt.Errorf("card %s: %w", name, err))
		}
		loaded[name] = component{declaration.(map[string]any), compiler.MustCompile(address)}
	}
	return loaded
}

// Parameters is what a model may pass for a card: the fields of all components
// together, because not every model provider accepts alternatives.
func Parameters() json.RawMessage {
	properties := map[string]any{}
	for _, name := range components {
		for field, declaration := range catalog[name].declaration["properties"].(map[string]any) {
			properties[field] = declaration
		}
	}
	properties["component"] = map[string]any{"type": "string", "enum": components}
	raw, err := json.Marshal(map[string]any{"type": "object", "required": []string{"component", "text"}, "properties": properties})
	if err != nil {
		panic(err)
	}
	return raw
}

// Card is a card as it is saved with the result of show_card.
type Card map[string]any

// New makes a card of what a model wrote. It keeps only the fields its component has.
func New(raw json.RawMessage) (Card, error) {
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	fields, _ := value.(map[string]any)
	name, _ := fields["component"].(string)
	found, ok := catalog[name]
	if !ok {
		return nil, fmt.Errorf("component must be one of %s", strings.Join(components, ", "))
	}
	card := keep(found.declaration, fields).(map[string]any)
	if err := found.schema.Validate(card); err != nil {
		return nil, fmt.Errorf("invalid %s card: %w", name, err)
	}
	if name == "Choice" {
		// The answer is the label, on one line of a message.
		var labels []string
		for _, option := range card["options"].([]any) {
			label := strings.Join(strings.Fields(option.(map[string]any)["label"].(string)), " ")
			if slices.Contains(labels, label) {
				return nil, fmt.Errorf("two options have the label %q", label)
			}
			labels = append(labels, label)
		}
	}
	card["version"] = Version
	return card, nil
}

// keep returns value without the object fields that its schema does not declare.
func keep(schema, value any) any {
	declaration, _ := schema.(map[string]any)
	switch value := value.(type) {
	case map[string]any:
		properties, ok := declaration["properties"].(map[string]any)
		if !ok {
			return value
		}
		kept := map[string]any{}
		for field, child := range value {
			if property, known := properties[field]; known {
				kept[field] = keep(property, child)
			}
		}
		return kept
	case []any:
		kept := make([]any, len(value))
		for i, item := range value {
			kept[i] = keep(declaration["items"], item)
		}
		return kept
	}
	return value
}

// Saved tells whether raw has the frame of a card. It says nothing about the
// component, because an app shows the text of one that it does not know.
func Saved(raw json.RawMessage) bool {
	var card struct {
		Version         int
		Component, Text string
	}
	return json.Unmarshal(raw, &card) == nil && card.Version > 0 && card.Component != "" && strings.TrimSpace(card.Text) != ""
}
