package topics

import (
	"slices"
	"strings"
	"unicode"
)

// ResolveTags resolves names when a message is accepted. The caller saves the
// slugs with that message, so later renames cannot change what it referred to.
// A @slug also resolves, unless it is now the title of another topic.
func (s *Service) ResolveTags(text string) ([]string, error) {
	slugs, _, err := s.ResolveTagsWith(text, nil)
	return slugs, err
}

// Named is something other than a topic that the owner can tag, such as an App.
type Named struct{ Name, ID string }

// ResolveTagsWith also finds others by name and returns their IDs. The longest name wins,
// so "@Travel budget" is the App of that name and not the topic Travel. Things with the
// same name are all meant.
func (s *Service) ResolveTagsWith(text string, others []Named) (slugs, ids []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	topics, err := s.list(false)
	if err != nil {
		return nil, nil, err
	}
	type tag struct{ name, slug, id string }
	var names []tag
	// The owner tags the title they see now, so it wins over a slug another topic
	// kept from its old name. Of equal titles, the topic made with it comes first.
	for _, topic := range topics {
		if topic.Slug == slugOf(topic.Title) {
			names = append(names, tag{name: topic.Title, slug: topic.Slug})
		}
	}
	for _, topic := range topics {
		names = append(names, tag{name: topic.Title, slug: topic.Slug})
	}
	for _, topic := range topics {
		names = append(names, tag{name: topic.Slug, slug: topic.Slug})
	}
	for _, other := range others {
		if other.Name != "" {
			names = append(names, tag{name: other.Name, id: other.ID})
		}
	}
	slices.SortStableFunc(names, func(a, b tag) int { return len([]rune(b.name)) - len([]rune(a.name)) })
	slugs = []string{}
	runes := []rune(text)
	for at, r := range runes {
		if r != '@' || at > 0 && (tagWord(runes[at-1]) || runes[at-1] == '@') {
			continue
		}
		found, topic := 0, false
		for _, name := range names {
			count := len([]rune(name.name))
			if count < found {
				break
			}
			end := at + 1 + count
			if end > len(runes) || !strings.EqualFold(string(runes[at+1:end]), name.name) {
				continue
			}
			if end < len(runes) && (tagWord(runes[end]) || runes[end] == '.' && end+1 < len(runes) && tagWord(runes[end+1])) {
				continue
			}
			found = count
			switch {
			case name.id != "":
				if !slices.Contains(ids, name.id) {
					ids = append(ids, name.id)
				}
			case !topic:
				topic = true
				if !slices.Contains(slugs, name.slug) {
					slugs = append(slugs, name.slug)
				}
			}
		}
	}
	return slugs, ids, nil
}
func tagWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '_' || r == '-'
}
