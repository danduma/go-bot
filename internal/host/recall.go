package host

import (
	"encoding/json"
	"log/slog"
	"strings"

	"gopkg.in/yaml.v3"

	"kami/harness/memory"
	"kami/harness/recall"
	"kami/harness/schedule"
	"kami/internal/board"
	"kami/internal/topics"
)

// The service supplies member-chat bindings. Notes alone also work in saved
// simulator fixtures that have no topic state file.
func recallPlace(folder *memory.Folder, id string, main bool, pages *board.Store, turn recall.Turn, services ...*topics.Service) recall.Turn {
	turn.Main = main
	if main {
		turn.Topic = ""
		// A morning message tells of every topic, so what is muted in one is muted there.
		turn.AllRules = turn.AllRules || schedule.ForMainChat(turn.Scheduled)
	}
	turn.Audience = "owner"
	notes, _ := folder.Notes()
	for _, n := range notes {
		if main || n.Type != "Topic" {
			continue
		}
		// Read the topic chat link, never a mention in the body.
		var link struct {
			Session string `yaml:"x-session"`
		}
		if yaml.NewDecoder(strings.NewReader(string(n.Bytes()))).Decode(&link) == nil && link.Session == id {
			parts := strings.Split(n.Path, "/")
			if len(parts) > 1 {
				turn.Topic = parts[1]
			}
		}

	}
	if len(services) > 0 && services[0] != nil {
		service := services[0]
		if !main {
			if slug, err := service.ChatTopic(id); err == nil {
				turn.Topic = slug
			} else {
				slog.Warn("read chat topic for recall", "session", id, "error", err)
			}
		}
		if turn.MessageTopics == nil {
			turn.MessageTopics = recallTopicTags(service, turn.Message)
		}
		tags := make([][]string, len(turn.History))
		for i, text := range turn.History {
			if i < len(turn.HistoryTopics) && turn.HistoryTopics[i] != nil {
				tags[i] = turn.HistoryTopics[i]
			} else {
				tags[i] = recallTopicTags(service, text)
			}
		}
		turn.HistoryTopics = tags
	}
	if pages != nil {
		for _, g := range pages.Snapshot().Goals {
			if g.Done {
				continue
			}
			raw, _ := json.Marshal(g)
			turn.Goals = append(turn.Goals, recall.Goal{Path: "goal:" + g.ID, Topic: g.Topic, Text: string(raw)})
		}
	}
	return turn
}

// Saved slugs win over names; resolve text only for fixtures without metadata.
func recallTopicTags(service *topics.Service, text string) []string {
	slugs, err := service.ResolveTags(text)
	if err != nil {
		slog.Warn("resolve recall topic tags", "error", err)
		return nil
	}
	return slugs
}
