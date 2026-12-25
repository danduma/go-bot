package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Corrections is how often an agent may correct an answer that does not match its schema.
const Corrections = 2

const answerSchemaURL = "https://kami.invalid/answer.json"

// Answer is what an agent with a schema has to end with. It needs only the text of the
// agent's messages, so it works the same with every CLI.
type Answer struct {
	text   string
	schema *jsonschema.Schema
}

func NewAnswer(schema map[string]any) (*Answer, error) {
	if err := validateSchema(schema, true); err != nil {
		return nil, fmt.Errorf("agent() schema: %w", err)
	}
	text, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	declaration, err := jsonschema.UnmarshalJSON(strings.NewReader(string(text)))
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	if err := compiler.AddResource(answerSchemaURL, declaration); err != nil {
		return nil, err
	}
	compiled, err := compiler.Compile(answerSchemaURL)
	if err != nil {
		return nil, fmt.Errorf("agent() schema: %w", err)
	}
	return &Answer{text: string(text), schema: compiled}, nil
}

// Ask adds to a prompt how the agent has to answer.
func (a *Answer) Ask(prompt string) string {
	return prompt + "\n\nA program reads your answer. Your last message must be only one JSON value that matches this JSON Schema, with no other text:\n" + a.text
}

// Correct is the message to an agent whose answer Read refused.
func (a *Answer) Correct(problem error) string {
	return "Your last message cannot be used: " + problem.Error() + "\n\nAnswer again with only one JSON value that matches this JSON Schema, with no other text:\n" + a.text
}

// Read returns the value in an agent's last message.
func (a *Answer) Read(text string) (any, error) {
	text = unfenced(text)
	value, err := jsonschema.UnmarshalJSON(strings.NewReader(text))
	if err != nil {
		return nil, fmt.Errorf("the answer is not one JSON value: %w", err)
	}
	if err := a.schema.Validate(value); err != nil {
		var invalid *jsonschema.ValidationError
		if errors.As(err, &invalid) {
			// The first line only names the schema's URL.
			if _, problems, found := strings.Cut(err.Error(), "\n"); found {
				return nil, fmt.Errorf("the answer does not match the schema:\n%s", problems)
			}
		}
		return nil, fmt.Errorf("the answer does not match the schema: %w", err)
	}
	var plain any // Numbers as the script knows them.
	err = json.Unmarshal([]byte(text), &plain)
	return plain, err
}

// unfenced takes off a Markdown fence around the whole text. Models often add one, and it
// is not worth another turn.
func unfenced(text string) string {
	text = strings.TrimSpace(text)
	first, rest, found := strings.Cut(text, "\n")
	inside, closed := strings.CutSuffix(rest, "```")
	if language := strings.TrimSpace(strings.TrimPrefix(first, "```")); found && closed && strings.HasPrefix(first, "```") && (language == "" || strings.EqualFold(language, "json")) {
		return strings.TrimSpace(inside)
	}
	return text
}
