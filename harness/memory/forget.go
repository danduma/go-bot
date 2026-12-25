package memory

import (
	"regexp"
	"slices"
	"strings"
)

// phrasesPattern matches any of the phrases as words that may be wrapped over lines, or
// joined by dashes as in the path of a note, such as people/anna-smith.md.
// Without phrases it is nil.
func phrasesPattern(phrases []string) *regexp.Regexp {
	var all []string
	for _, phrase := range phrases {
		words := strings.Fields(phrase)
		for i := range words {
			words[i] = regexp.QuoteMeta(words[i])
		}
		if len(words) > 0 {
			all = append(all, strings.Join(words, `[\s_-]+`))
		}
	}
	if len(all) == 0 {
		return nil
	}
	return regexp.MustCompile(`(?i)` + strings.Join(all, "|"))
}

// A sentence is the smallest part that is cut. A line of a list or a heading is one
// part, since half of it says something else or nothing.
var (
	between = regexp.MustCompile(`(?:\r?\n[ \t]*)+(?:\r?\n)|\r?\n`)
	listed  = regexp.MustCompile(`^[ \t]*(?:#+|[-*+>]|\d+[.)])[ \t]`)
	// What a fact was before is one part too: half of "Av. Nova 3, until May" is still it.
	earlier = regexp.MustCompile(`^[ \t]*Earlier:`)
)

// cut removes the sentences that hold a phrase and returns them.
func cut(text string, phrase *regexp.Regexp) (string, []string) {
	hits := phrase.FindAllStringIndex(text, -1)
	if len(hits) == 0 {
		return text, nil
	}
	var out strings.Builder
	var removed []string
	start, gap := 0, "" // gap is what stands between the last block and this one
	for start < len(text) {
		end, next := len(text), len(text)
		for _, at := range between.FindAllStringIndex(text[start:], -1) {
			// A single line break ends a block only before or after a line of a list.
			blank := strings.Count(text[start+at[0]:start+at[1]], "\n") > 1
			after := text[start+at[1]:]
			if blank || listed.MatchString(after) || earlier.MatchString(after) || earlier.MatchString(text[start:]) {
				end, next = start+at[0], start+at[1]
				break
			}
		}
		kept := ""
		some := false
		keep := func(from, to int) {
			if slices.ContainsFunc(hits, func(hit []int) bool { return hit[0] < to && from < hit[1] }) {
				removed, some = append(removed, strings.TrimSpace(text[from:to])), true
			} else {
				kept += text[from:to]
			}
		}
		from := start
		if !listed.MatchString(text[start:end]) && !earlier.MatchString(text[start:end]) {
			for _, at := range sentence.FindAllStringIndex(text[start:end], -1) {
				keep(from, start+at[1])
				from = start + at[1]
			}
		}
		if from < end {
			keep(from, end)
		}
		if !some || strings.TrimSpace(kept) != "" {
			out.WriteString(gap + kept)
		}
		start, gap = next, text[end:next]
	}
	return out.String() + gap, removed
}
