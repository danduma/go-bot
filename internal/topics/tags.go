package topics

import (
	"slices"
	"strings"
	"unicode"
)

// ResolveTags resolves names when a message is accepted. The caller saves the
// slugs with that message, so later renames cannot change what it referred to.
// Stable @slug spellings also resolve when replaying an already stored message.
func (s *Service) ResolveTags(text string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	topics, err := s.list(false)
	if err != nil {
		return nil, err
	}
	type tag struct{ name, slug string }
	var names []tag
	// Canonical slugs win over titles: a rename cannot steal an existing tag.
	for _, topic := range topics {
		names = append(names, tag{topic.Slug, topic.Slug})
	}
	for _, topic := range topics {
		names = append(names, tag{topic.Title, topic.Slug})
	}
	slices.SortStableFunc(names, func(a, b tag) int { return len([]rune(b.name)) - len([]rune(a.name)) })
	result := []string{}
	runes := []rune(text)
	for at, r := range runes {
		if r != '@' || at > 0 && (tagWord(runes[at-1]) || runes[at-1] == '@') {
			continue
		}
		for _, name := range names {
			count := len([]rune(name.name))
			end := at + 1 + count
			if end > len(runes) || !strings.EqualFold(string(runes[at+1:end]), name.name) {
				continue
			}
			if end < len(runes) && (tagWord(runes[end]) || runes[end] == '.' && end+1 < len(runes) && tagWord(runes[end+1])) {
				continue
			}
			if !slices.Contains(result, name.slug) {
				result = append(result, name.slug)
			}
			break
		}
	}
	return result, nil
}
func tagWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '_' || r == '-'
}
