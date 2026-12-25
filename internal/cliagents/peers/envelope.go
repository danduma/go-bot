// Package peers is the form in which one agent's words reach another.
package peers

import (
	"html"
	"regexp"

	"kami/enginebridge"
)

// Sender is known from the session that calls, never from what an agent writes.
type Sender struct {
	ID, Name, Task string
}

var tag = regexp.MustCompile(`(?i)<(\s*/?\s*peer-message)`)

// Envelope puts a message between tags that name its sender. Tags inside the text become
// harmless, so that nobody can end the envelope and begin one in another name.
func Envelope(from Sender, text string) string {
	return `<peer-message from_agent_id="` + html.EscapeString(from.ID) + `" from_name="` + html.EscapeString(from.Name) +
		`" task="` + html.EscapeString(from.Task) + `">` + tag.ReplaceAllString(text, "&lt;$1") + `</peer-message>`
}

// Input is the envelope as a message for the engine. Its author is an agent, so that it
// never counts as something the user said.
func Input(from Sender, text string) enginebridge.Input {
	return enginebridge.Input{Observations: []enginebridge.Observation{{
		SourceRef: "agent:" + from.ID, Author: enginebridge.Author{ID: from.ID, Kind: "agent", Label: from.Name},
		Content: []enginebridge.ContentBlock{{Type: "text", Text: Envelope(from, text)}},
	}}}
}
