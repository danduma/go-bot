package board

import (
	"slices"
	"strings"

	"kami/harness/memory"
)

// The model reads the goals, ideas, posts and the owner's own descriptions, so what
// has to be forgotten goes from them too. The name that the owner gave Kami stays, like
// the name of a topic. Pictures and notices are only shown to the owner.

// PreviewForget tells what ForgetApproved would remove, and changes nothing.
func (s *Store) PreviewForget(phrases memory.Phrases) []memory.NoteCut {
	state := s.Snapshot()
	return state.forget(phrases)
}

// ForgetApproved removes the phrases from the pages. If there is more to remove than
// these cuts, nothing is changed and the error is memory.ErrChanged.
func (s *Store) ForgetApproved(phrases memory.Phrases, cuts []memory.NoteCut) (gone []memory.NoteCut, err error) {
	if len(s.PreviewForget(phrases)) == 0 {
		return nil, nil // Nothing to write.
	}
	err = s.change(func(state *State) error {
		if gone = state.forget(phrases); !memory.Approved(gone, cuts) {
			return memory.ErrChanged
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gone, nil
}

// forget edits a copy of the state. A row goes as a whole if its title holds a phrase or
// it says nothing without it; otherwise only the sentences go.
func (s *State) forget(phrases memory.Phrases) []memory.NoteCut {
	var all, gone []memory.NoteCut
	s.Goals, gone = memory.ForgetRows(s.Goals, func(goal *Goal) memory.NoteCut {
		cut := memory.NoteCut{Path: "goal:" + goal.ID, Title: "Goal: " + goal.Title}
		if phrases.In(goal.Title) {
			cut.TakeAll(goal.Title, goal.Detail, goal.Progress, goal.Due)
			return cut
		}
		cut.Take(phrases, &goal.Detail)
		cut.Take(phrases, &goal.Progress)
		cut.Take(phrases, &goal.Due)
		return cut
	})
	all = append(all, gone...)
	s.Ideas, gone = memory.ForgetRows(s.Ideas, func(idea *Idea) memory.NoteCut {
		cut, before := memory.NoteCut{Path: "idea:" + idea.ID, Title: "Idea: " + idea.Title}, *idea
		cut.Take(phrases, &idea.Detail)
		cut.Take(phrases, &idea.Category)
		cut.Take(phrases, &idea.Prompt)
		if phrases.In(idea.Title) || len(cut.Texts) > 0 && idea.Prompt == "" {
			cut.TakeAll(before.Title, before.Detail, before.Category, before.Prompt)
		}
		return cut
	})
	all = append(all, gone...)
	s.Feed, gone = memory.ForgetRows(s.Feed, func(post *Post) memory.NoteCut {
		cut, before := memory.NoteCut{Path: "post:" + post.ID, Title: "Post: " + post.Title}, *post
		cut.Take(phrases, &post.Body)
		cut.Take(phrases, &post.Topic)
		post.Sources = nil // Not the list that the state still in use has.
		var links []string
		for _, source := range before.Sources {
			link := strings.TrimSpace(source.Title + " " + source.URL)
			links = append(links, link)
			if phrases.In(source.Title) || phrases.In(source.URL) {
				cut.Texts = append(cut.Texts, link)
			} else {
				post.Sources = append(post.Sources, source)
			}
		}
		if phrases.In(post.Title) || len(cut.Texts) > 0 && post.Body == "" {
			cut.TakeAll(slices.Concat([]string{before.Title, before.Body, before.Topic}, links)...)
		}
		return cut
	})
	all = append(all, gone...)
	for _, own := range []struct {
		path, title string
		text        *string
	}{{"feedBrief", "What you want in the feed", &s.FeedBrief}, {"personality", "Kami's personality", &s.Personality}} {
		cut := memory.NoteCut{Path: own.path, Title: own.title}
		if cut.Take(phrases, own.text); len(cut.Texts) > 0 {
			all = append(all, cut)
		}
	}
	return all
}
