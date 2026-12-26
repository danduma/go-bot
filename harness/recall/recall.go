// Package recall chooses the memory needed by one incoming message.
package recall

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"kami/harness/memory"
)

//go:embed prompts/folder.md
var FolderRules string

//go:embed prompts/scout.md
var ScoutPrompt string

type Turn struct {
	Message string `json:"message"`
	// Non-nil topics were resolved by the Host when the message was accepted.
	// Keep those bindings across renames without rewriting the owner's words.
	MessageTopics []string   `json:"-"`
	HistoryTopics [][]string `json:"-"`
	// History is what the owner wrote in the last turns, for the topics they tagged.
	History []string `json:"-"`
	// Recent is the conversation of the last turns, with what Kami answered.
	Recent []string `json:"recent"`
	// Now is in the owner's time zone.
	Now        time.Time `json:"-"`
	Topic      string    `json:"topic"`
	App        string    `json:"app,omitempty"`
	Audience   string    `json:"audience"`
	Main       bool      `json:"main"`
	Background bool      `json:"background"`
	// AllRules adds the preferences of every active topic, for the Agent that decides
	// what the owner hears of any of them.
	AllRules bool `json:"-"`
	// Scheduled is the text of the schedule message that the present turn is for, if any.
	Scheduled string   `json:"-"`
	Oracle    []string `json:"oracle,omitempty"`
	Goals     []Goal   `json:"goals,omitempty"`
}
type Goal struct{ Path, Topic, Text string }
type Pick struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Why  string `json:"why,omitempty"` // always, all, topic, match, scout, dates, goal or oracle
}
type Dates struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}
type Selection struct {
	Notes []Pick  `json:"notes"`
	Dates []Dates `json:"dates"`
}
type ScoutInput struct {
	Turn  Turn   `json:"turn"`
	Now   string `json:"now"` // with the weekday, for dates such as "next Friday"
	Index string `json:"index"`
	Grep  string `json:"grep"`
}
type Result struct {
	Policy      string `json:"policy"`
	Notes       []Pick `json:"notes"`
	Always      string `json:"always"`
	AlwaysUser  string `json:"-"`
	AlwaysNotes string `json:"-"`
	AlwaysGoals string `json:"-"`
	Chosen      string `json:"chosen"`
	Failure     string `json:"failure,omitempty"`
}
type Engine struct {
	AllowNote func(string) bool
	Folder    *memory.Folder
	Scout     func(context.Context, ScoutInput) (Selection, error)
	Calendar  memory.Calendar
	History   func(context.Context, Turn, int) (string, error)
}

func ValidPolicy(policy string) bool {
	return slices.Contains([]string{"none", "full", "grep", "folder", "walls", "scout", "oracle"}, policy)
}

func (e Engine) Recall(ctx context.Context, policy string, turn Turn) (Result, error) {
	out := Result{Policy: policy, Notes: []Pick{}}
	if !ValidPolicy(policy) {
		return out, fmt.Errorf("unknown recall policy %q", policy)
	}
	if policy == "none" || e.Folder == nil {
		return out, nil
	}
	// What can still be recalled is worth more than no answer at all.
	failed := func(err error) {
		out.Failure = err.Error()
		slog.Warn("memory.recall.failed", "policy", policy, "error", err)
	}
	notes, err := e.Folder.Notes()
	if err != nil {
		slog.Warn("read recall notes", "error", err)
		if len(notes) == 0 {
			return out, err
		}
	}
	// Apply the existing runtime-section permissions before exposing notes to
	// any policy, including the scout's index and grep excerpts.
	if e.AllowNote != nil {
		notes = slices.DeleteFunc(notes, func(n memory.Note) bool { return !e.AllowNote(n.Path) })
	}
	topics := map[string]bool{strings.ToLower(turn.Topic): true}
	type taggedMessage struct {
		text   string
		topics []string
	}
	recent := make([]taggedMessage, 0, len(turn.History)+1)
	for i, text := range turn.History {
		var tags []string
		if i < len(turn.HistoryTopics) {
			tags = turn.HistoryTopics[i]
		}
		recent = append(recent, taggedMessage{text, tags})
	}
	if turn.Message != "" {
		recent = append(recent, taggedMessage{turn.Message, turn.MessageTopics})
	}
	if len(recent) > 6 {
		recent = recent[len(recent)-6:]
	}
	for _, n := range notes {
		if path.Base(n.Path) != "topic.md" || n.State == "archived" {
			continue
		}
		slug := path.Base(path.Dir(n.Path))
		for _, message := range recent {
			if message.topics != nil {
				if slices.Contains(message.topics, slug) {
					topics[slug] = true
				}
				continue
			}
			for _, word := range strings.FieldsFunc(strings.ToLower(message.text), func(r rune) bool {
				return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '@' && r != '-' && r != '_'
			}) {
				if word == "@"+strings.ToLower(n.Title) || word == "@"+slug {
					topics[slug] = true
				}
			}
		}
	}
	rules := map[string]bool{}
	for _, n := range notes {
		if turn.AllRules && path.Base(n.Path) == "topic.md" && n.State != "archived" {
			rules[path.Base(path.Dir(n.Path))] = true
		}
	}
	all := map[string]memory.Note{}
	always := map[string]bool{}
	for _, n := range notes {
		all[n.Path] = n
		parts := strings.Split(n.Path, "/")
		topicRule := len(parts) == 3 && parts[0] == "topics" && (topics[parts[1]] && parts[2] == "topic.md" || (topics[parts[1]] || rules[parts[1]]) && parts[2] == "preferences.md")
		if n.Path == memory.CorePath || n.Path == memory.PreferencesPath || topicRule {
			always[n.Path] = true
			out.Always += render(n, "silent")
			if strings.HasPrefix(n.Path, "me/") {
				out.AlwaysUser += render(n, "silent")
			} else {
				out.AlwaysNotes += render(n, "silent")
			}
			out.Notes = append(out.Notes, Pick{n.Path, "silent", "always"})
		} else if policy != "walls" && (turn.Main || turn.Topic == "") && n.Type == "Topic" && n.State != "archived" {
			line := "\n[" + n.Path + "] " + n.Title + ": " + n.Description + "\n"
			out.Always += line
			out.AlwaysNotes += line
		}
	}
	if policy == "folder" {
		out.Always += "\n" + FolderRules + "\n" + LearningRules
		out.AlwaysNotes += "\n" + FolderRules + "\n" + LearningRules
	}
	var selected []Pick
	// Background work gets the stable context and reads further notes itself.
	if !turn.Background {
		var matches []Pick
		if policy == "grep" || policy == "scout" {
			var grepErr error
			matches, grepErr = e.grep(ctx, turn.Message)
			if grepErr != nil {
				if ctx.Err() != nil {
					return out, ctx.Err()
				}
				failed(grepErr)
			}
		}
		switch policy {
		case "full", "walls":
			for _, n := range notes {
				if policy == "full" || strings.HasPrefix(n.Path, "me/") || allowedTopic(n.Path, topics) {
					why := "all"
					if policy == "walls" {
						why = "topic"
					}
					selected = append(selected, Pick{n.Path, "silent", why})
				}
			}
		case "oracle":
			for _, p := range turn.Oracle {
				selected = append(selected, Pick{p, "silent", "oracle"})
			}
		case "grep":
			selected = matches
		case "scout":
			var index strings.Builder
			for _, n := range notes {
				fmt.Fprintf(&index, "[%s] %s: %s\n", n.Path, n.Title, n.Description)
			}
			for _, g := range turn.Goals {
				fmt.Fprintf(&index, "[%s] Goal: %s\n", g.Path, g.Text)
			}
			var lines strings.Builder
			for _, p := range matches {
				if n, ok := all[p.Path]; ok {
					fmt.Fprintf(&lines, "[%s]\n", p.Path)
					count := 0
					for _, line := range strings.Split(n.Text(), "\n") {
						if matchesText(turn.Message, line) {
							lines.WriteString(line + "\n")
							count++
							if count == 5 {
								break
							}
						}
					}
				}
			}
			var choice Selection
			scoutErr := errors.New("scout unavailable")
			if e.Scout != nil {
				for attempt := 0; attempt < 2; attempt++ {
					choice, scoutErr = e.Scout(ctx, ScoutInput{Turn: turn, Now: turn.Now.Format("Monday 2006-01-02T15:04:05Z07:00"), Index: index.String(), Grep: lines.String()})
					if scoutErr == nil {
						break
					}
					if ctx.Err() != nil {
						return out, ctx.Err()
					}
				}
			}
			if scoutErr != nil {
				failed(scoutErr)
				selected = matches
			} else {
				for _, p := range choice.Notes {
					selected = append(selected, Pick{p.Path, p.Mode, "scout"})
				}
				for _, dates := range choice.Dates {
					overlap, err := e.Folder.Overlapping(ctx, e.Calendar, dates.From, dates.To)
					if err != nil { // What could be read is in overlap.
						if ctx.Err() != nil {
							return out, ctx.Err()
						}
						failed(err)
					}
					for _, n := range overlap {
						if strings.HasPrefix(n.Path, "calendar:") {
							out.Chosen += "\n[" + n.Path + "] (mention) " + n.Title + " " + n.Dates + "\n"
							out.Notes = append(out.Notes, Pick{n.Path, "mention", "dates"})
						} else {
							selected = append(selected, Pick{n.Path, "mention", "dates"})
						}
					}
				}
			}
		}
	}
	for _, p := range selected {
		n, ok := all[p.Path]
		if !ok || always[p.Path] {
			continue
		}
		always[p.Path] = true
		if p.Mode != "mention" {
			p.Mode = "silent"
		}
		text := render(n, p.Mode)
		if policy == "full" && len(out.Chosen)+len(text) > 128<<10 {
			continue
		}
		out.Notes = append(out.Notes, p)
		out.Chosen += text
	}
	for _, g := range turn.Goals {
		if turn.Topic != "" && g.Topic == turn.Topic {
			line := "\n[" + g.Path + "] " + g.Text
			out.Always += line
			out.AlwaysGoals += line
			out.Notes = append(out.Notes, Pick{g.Path, "silent", "always"})
		} else if !turn.Background && (policy == "full" || policy == "walls" && g.Topic != "" && topics[g.Topic] || policy == "grep" && matchesText(turn.Message, g.Text) || slices.ContainsFunc(selected, func(p Pick) bool { return p.Path == g.Path })) {
			mode := "silent"
			if index := slices.IndexFunc(selected, func(p Pick) bool { return p.Path == g.Path }); index >= 0 && selected[index].Mode == "mention" {
				mode = "mention"
			}
			out.Chosen += "\n[" + g.Path + "] (" + mode + ") " + g.Text
			out.Notes = append(out.Notes, Pick{g.Path, mode, "goal"})
		}
	}
	if policy == "full" && e.History != nil && !turn.Background {
		history, err := e.History(ctx, turn, (128<<10)-len(out.Chosen))
		if err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			failed(err)
		}
		if history != "" {
			out.Chosen += "\n" + history
		}
	}
	return out, nil
}
func allowedTopic(p string, topics map[string]bool) bool {
	parts := strings.Split(p, "/")
	return len(parts) > 2 && parts[0] == "topics" && topics[parts[1]]
}
func render(n memory.Note, mode string) string {
	return "\n[" + n.Path + "] (" + mode + ") " + n.Title + "\n" + n.Text() + "\n"
}
func wordsOf(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}
func matchesText(query, text string) bool {
	for _, w := range wordsOf(strings.ToLower(query)) {
		if strings.Contains(strings.ToLower(text), w) {
			return true
		}
	}
	return false
}
func (e Engine) grep(ctx context.Context, query string) ([]Pick, error) {
	words := wordsOf(query)
	if len(words) == 0 {
		return nil, nil
	}
	args := []string{"--files-with-matches", "--fixed-strings", "--ignore-case", "--glob", "*.md"}
	for _, word := range words {
		args = append(args, "-e", word)
	}
	args = append(args, "--", ".")
	cmd := exec.CommandContext(ctx, "rg", args...)
	cmd.Dir = e.Folder.Root()
	raw, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return nil, err
		}
	}
	var out []Pick
	scores := map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		p := strings.TrimPrefix(line, "./")
		if p == "" || slices.Contains([]string{"agents.md", "claude.md", "index.md", "log.md"}, strings.ToLower(path.Base(p))) {
			continue
		}
		note, err := e.Folder.Read(p)
		if err != nil {
			slog.Warn("read grep match", "path", p, "error", err)
			continue
		}
		text := strings.ToLower(note.Title + "\n" + note.Text())
		for _, word := range words {
			if strings.Contains(text, strings.ToLower(word)) {
				scores[p]++
			}
		}
		out = append(out, Pick{p, "silent", "match"})
	}
	slices.SortFunc(out, func(a, b Pick) int {
		if scores[a.Path] != scores[b.Path] {
			return scores[b.Path] - scores[a.Path]
		}
		return strings.Compare(a.Path, b.Path)
	})
	if len(out) > 20 {
		out = out[:20]
	}
	return out, nil
}
