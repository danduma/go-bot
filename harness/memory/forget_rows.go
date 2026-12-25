package memory

import (
	"slices"
	"strings"
)

// Facts are also kept in rows outside the notes, such as goals and planned work. They
// are forgotten like notes: a sentence at a time, and no more than the owner saw.

// Take cuts the phrases out of one text of a row and adds what went to the cut.
func (c *NoteCut) Take(phrases Phrases, text *string) {
	rest, removed := phrases.Cut(*text)
	if len(removed) > 0 {
		*text = strings.TrimSpace(rest)
		c.Texts = append(c.Texts, removed...)
	}
}

// TakeAll makes the cut one of the whole row, which says these texts.
func (c *NoteCut) TakeAll(texts ...string) {
	c.Whole = true
	c.Texts = slices.DeleteFunc(texts, func(text string) bool { return strings.TrimSpace(text) == "" })
}

// approvedBy tells whether the owner saw all of this cut among those.
func (c NoteCut) approvedBy(cuts []NoteCut) bool {
	at := slices.IndexFunc(cuts, func(seen NoteCut) bool { return seen.Path == c.Path })
	return at >= 0 && (cuts[at].Whole || !c.Whole) &&
		!slices.ContainsFunc(c.Texts, func(text string) bool { return !slices.Contains(cuts[at].Texts, text) })
}

// Approved tells whether the owner saw everything that would go now.
func Approved(now, seen []NoteCut) bool {
	return !slices.ContainsFunc(now, func(c NoteCut) bool { return !c.approvedBy(seen) })
}

// ForgetRows gives the rows without what edit takes out of each, and the cuts. edit gets
// a copy of the row, which it must not share lists with.
func ForgetRows[T any](rows []T, edit func(*T) NoteCut) (kept []T, gone []NoteCut) {
	for _, row := range rows {
		cut := edit(&row)
		if len(cut.Texts) > 0 {
			gone = append(gone, cut)
		}
		if !cut.Whole {
			kept = append(kept, row)
		}
	}
	return kept, gone
}
