package host

import (
	"encoding/json"
	"strings"

	"gopkg.in/yaml.v3"

	"kami/harness/memory"
	"kami/harness/recall"
	"kami/internal/board"
)

// Topic ownership is read from topic notes until the topics service supplies
// the chat/app labels. This also works in saved simulator fixtures.
func recallPlace(folder *memory.Folder, id string, main bool, pages *board.Store, turn recall.Turn) recall.Turn {
	turn.Main = main
	turn.Audience = "owner"
	notes, _ := folder.Notes()
	for _, n := range notes {
		if n.Type != "Topic" {
			continue
		}
		// Read the topic chat link, never a mention in the body.
		var link struct {
			Chat    string `yaml:"x-chat"`
			Session string `yaml:"x-session"`
		}
		if yaml.NewDecoder(strings.NewReader(string(n.Bytes()))).Decode(&link) == nil && (link.Chat == id || link.Session == id) {
			parts := strings.Split(n.Path, "/")
			if len(parts) > 1 {
				turn.Topic = parts[1]
			}
		}

	}
	if pages != nil {
		for _, g := range pages.Snapshot().Goals {
			if g.Done {
				continue
			}
			raw, _ := json.Marshal(g)
			turn.Goals = append(turn.Goals, recall.Goal{Path: "goal:" + g.ID, Text: string(raw)})
		}
	}
	return turn
}
