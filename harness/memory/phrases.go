package memory

import (
	"errors"
	"regexp"
	"strings"
)

// Phrases identify a fact that has to be forgotten. Notes are cut by Forget. Other
// places that hold the fact, such as chats, find and cut it the same way with these.
type Phrases struct{ pattern *regexp.Regexp }

func NewPhrases(phrases []string) (Phrases, error) {
	pattern := phrasesPattern(phrases)
	if pattern == nil {
		return Phrases{}, errors.New("say which phrases to forget")
	}
	return Phrases{pattern}, nil
}

// In reports whether the text holds one of the phrases.
func (p Phrases) In(text string) bool { return p.pattern.MatchString(text) }

// Cut gives the text without the sentences that hold a phrase, and those sentences.
func (p Phrases) Cut(text string) (rest string, removed []string) { return cut(text, p.pattern) }

// Facts are the sentences of a text that say enough to find it again word for word,
// for forgetting a whole note without other phrases.
func Facts(text string) []string {
	var facts []string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(marker.ReplaceAllString(strings.TrimSpace(line), ""))
		from := 0
		for _, at := range append(sentence.FindAllStringIndex(line, -1), []int{len(line), len(line)}) {
			if fact := strings.TrimSpace(line[from:at[1]]); len([]rune(fact)) >= 12 {
				facts = append(facts, fact)
			}
			from = at[1]
		}
	}
	return facts
}
