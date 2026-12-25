//go:build sim

package asof

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// A Gmail search has two kinds of terms. Words, senders and the like are about
// the message itself, which never changes, so Gmail answers them once and for
// all times. Dates and labels are answered here, for the simulated time.
type term interface{}

type (
	allOf []term
	anyOf []term
	not   struct{ of term }
	// word is a term for Gmail, as it was typed.
	word string
	// dated compares the arrival of a message. It is a time, or a distance to now.
	dated struct {
		since         bool // from this time on, otherwise before it
		at            int64
		years, months int
		days          int
		hours         int
	}
	// labelled asks for a label, by its id.
	labelled struct{ id, typed string }
	// anywhere is true for every message.
	anywhere struct{}
	// unanswerable is about something that the saved copy does not know.
	unanswerable string
)

type searchParser struct {
	tokens []string
	labels []label
}

// splitSearch cuts a search into brackets, operators and terms. A term keeps
// its quotes, and a "-" in front of anything is a token of its own.
func splitSearch(text string) (tokens []string) {
	runes := []rune(text)
	for i := 0; i < len(runes); {
		r := runes[i]
		switch {
		case unicode.IsSpace(r):
			i++
		case strings.ContainsRune("(){}|", r):
			tokens = append(tokens, string(r))
			i++
		case r == '-' && i+1 < len(runes) && !unicode.IsSpace(runes[i+1]):
			tokens = append(tokens, "-")
			i++
		default:
			start, quoted := i, false
			for ; i < len(runes); i++ {
				if runes[i] == '"' {
					quoted = !quoted
				} else if !quoted && (unicode.IsSpace(runes[i]) || strings.ContainsRune("(){}|", runes[i])) {
					break
				}
			}
			tokens = append(tokens, string(runes[start:i]))
		}
	}
	return tokens
}

func parseSearch(text string, labels []label) term {
	p := &searchParser{splitSearch(text), labels}
	all := allOf{}
	for len(p.tokens) > 0 {
		all = append(all, p.sequence("")...)
		if len(p.tokens) > 0 {
			p.tokens = p.tokens[1:] // A bracket that nothing opened means nothing.
		}
	}
	return all
}

// sequence reads terms up to the closing bracket. OR joins only the two terms
// beside it, as in Gmail.
func (p *searchParser) sequence(closing string) (out []term) {
	or := false
	for len(p.tokens) > 0 {
		token := p.tokens[0]
		if token == closing || closing == "" && (token == ")" || token == "}") {
			return out
		}
		if token == "OR" || token == "|" {
			p.tokens, or = p.tokens[1:], len(out) > 0
			continue
		}
		if token == "AND" {
			p.tokens = p.tokens[1:]
			continue
		}
		next := p.one("")
		if next == nil {
			continue
		}
		if or {
			last := len(out) - 1
			if group, ok := out[last].(anyOf); ok {
				out[last] = append(group, next)
			} else {
				out[last] = anyOf{out[last], next}
			}
			or = false
			continue
		}
		out = append(out, next)
	}
	return out
}

// one reads a term. operator is the one that stands before a bracket and
// belongs to each term in it, as in label:(work travel).
func (p *searchParser) one(operator string) term {
	token := p.tokens[0]
	p.tokens = p.tokens[1:]
	closing := map[string]string{"(": ")", "{": "}"}[token]
	switch {
	case token == "-":
		if len(p.tokens) == 0 {
			return nil
		}
		if of := p.one(operator); of != nil {
			return not{of}
		}
		return nil
	case closing != "":
		inner := []term{}
		if operator == "" {
			inner = p.sequence(closing)
		} else {
			for len(p.tokens) > 0 && p.tokens[0] != closing {
				if t := p.one(operator); t != nil {
					inner = append(inner, t)
				}
			}
		}
		if len(p.tokens) > 0 {
			p.tokens = p.tokens[1:]
		}
		if len(inner) == 0 {
			return nil
		}
		if token == "{" {
			return anyOf(inner)
		}
		return allOf(inner)
	case strings.ContainsAny(token, ")}|"):
		return nil
	}
	if operator != "" {
		return p.leaf(operator, token)
	}
	name, value, found := strings.Cut(token, ":")
	if !found || strings.HasPrefix(token, `"`) {
		return word(token)
	}
	name = strings.ToLower(strings.TrimPrefix(name, "+"))
	if value == "" && len(p.tokens) > 0 && (p.tokens[0] == "(" || p.tokens[0] == "{") {
		if slices.Contains([]string{"in", "is", "label", "category", "has"}, name) {
			return p.one(name)
		}
		return word(name + ":" + p.bracket()) // from:(ann bob) belongs together.
	}
	return p.leaf(name, value)
}

// bracket takes a whole bracket as it was typed.
func (p *searchParser) bracket() string {
	out, depth := "", 0
	for len(p.tokens) > 0 {
		token := p.tokens[0]
		p.tokens = p.tokens[1:]
		if out != "" && !strings.HasSuffix(out, "-") {
			out += " "
		}
		out += token
		switch token {
		case "(", "{":
			depth++
		case ")", "}":
			depth--
		}
		if depth == 0 {
			return out
		}
	}
	return out + strings.Repeat(")", depth)
}

func (p *searchParser) leaf(name, value string) term {
	typed := name + ":" + value
	value = strings.ToLower(strings.Trim(value, `"`))
	system := map[string]string{"inbox": "INBOX", "unread": "UNREAD", "sent": "SENT", "starred": "STARRED", "important": "IMPORTANT",
		"trash": "TRASH", "bin": "TRASH", "spam": "SPAM", "draft": "DRAFT", "drafts": "DRAFT"}
	switch name {
	case "after", "newer", "before", "older":
		if at, ok := searchDate(value); ok {
			return dated{since: name == "after" || name == "newer", at: at}
		}
		return unanswerable(typed)
	case "newer_than", "older_than":
		if len(value) < 2 {
			return unanswerable(typed)
		}
		n, err := strconv.Atoi(value[:len(value)-1])
		d := dated{since: name == "newer_than"}
		switch value[len(value)-1] {
		case 'h':
			d.hours = n
		case 'd':
			d.days = n
		case 'm':
			d.months = n
		case 'y':
			d.years = n
		default:
			n = 0
		}
		if err != nil || n <= 0 {
			return unanswerable(typed)
		}
		return d
	case "in", "is", "label":
		if id := system[value]; id != "" {
			return labelled{id, typed}
		}
		switch {
		case value == "read":
			return not{labelled{"UNREAD", "is:unread"}}
		case value == "anywhere" || value == "all":
			return anywhere{}
		case value == "archive":
			out := allOf{}
			for _, id := range []string{"INBOX", "SENT", "TRASH", "SPAM"} {
				out = append(out, not{labelled{id, "in:" + strings.ToLower(id)}})
			}
			return out
		case name != "is":
			for _, l := range p.labels {
				if labelName(l.name) == labelName(value) || strings.EqualFold(l.id, value) {
					return labelled{l.id, "label:" + labelName(l.name)}
				}
			}
		}
		return unanswerable(typed)
	case "category":
		if value == "primary" {
			value = "personal"
		}
		if slices.Contains([]string{"personal", "social", "promotions", "updates", "forums"}, value) {
			return labelled{"CATEGORY_" + strings.ToUpper(value), typed}
		}
	case "has":
		if value == "userlabels" || value == "nouserlabels" {
			own := anyOf{}
			for _, l := range p.labels {
				if !l.system {
					own = append(own, labelled{l.id, "label:" + labelName(l.name)})
				}
			}
			if value == "userlabels" {
				return own
			}
			return not{own}
		}
		if color, ok := strings.CutSuffix(value, "-star"); ok {
			return labelled{strings.ToUpper(color) + "_STAR", typed}
		}
	}
	return word(typed)
}

// labelName is how a search writes the name of a label.
func labelName(name string) string {
	return strings.NewReplacer(" ", "-", "/", "-", "&", "-", "(", "-", ")", "-").Replace(strings.ToLower(name))
}

// searchDate reads a date as Gmail's API does. Google's guide says that a day
// begins at midnight in California, but the owner's account starts it in UTC.
func searchDate(text string) (int64, bool) {
	if seconds, err := strconv.ParseInt(text, 10, 64); err == nil && len(text) > 8 {
		return seconds * 1000, true
	}
	for _, layout := range []string{"2006/1/2", "2006-1-2", "1/2/2006", "1-2-2006"} {
		if at, err := time.Parse(layout, text); err == nil {
			return at.UnixMilli(), true
		}
	}
	return 0, false
}

func (d dated) limit(now int64) int64 {
	if d.at != 0 {
		return d.at
	}
	return time.UnixMilli(now).UTC().AddDate(-d.years, -d.months, 0).Add(-time.Duration(d.days*24+d.hours) * time.Hour).UnixMilli()
}

// aboutMessage says that a term is for Gmail to answer.
func aboutMessage(t term) bool {
	switch t := t.(type) {
	case word:
		return true
	case not:
		return aboutMessage(t.of)
	case allOf:
		return len(t) > 0 && !slices.ContainsFunc(t, func(each term) bool { return !aboutMessage(each) })
	case anyOf:
		return len(t) > 0 && !slices.ContainsFunc(t, func(each term) bool { return !aboutMessage(each) })
	}
	return false
}

// notBinned is true for all of the oldest mail: the list of its ids was made
// without the bin and spam. Gmail would leave out what was binned since.
func notBinned(t term) bool {
	n, _ := t.(not)
	l, _ := n.of.(labelled)
	return l.id == "TRASH" || l.id == "SPAM"
}

// written turns a term back into a search of the oldest mail, with dates that
// do not depend on when it runs.
func written(t term, now int64) string {
	join := func(list []term) string {
		out := []string{}
		for _, each := range list {
			if text := written(each, now); text != "" {
				out = append(out, text)
			}
		}
		return strings.Join(out, " ")
	}
	switch t := t.(type) {
	case word:
		return string(t)
	case unanswerable:
		return string(t)
	case labelled:
		return t.typed
	case dated:
		name := "before"
		if t.since {
			name = "after"
		}
		return name + ":" + strconv.FormatInt(t.limit(now)/1000, 10)
	case not:
		if text := written(t.of, now); text != "" && !notBinned(t) {
			return "-" + text
		}
	case allOf:
		if text := join(t); text != "" {
			return "(" + text + ")"
		}
	case anyOf:
		if text := join(t); text != "" && !slices.ContainsFunc(t, notBinned) {
			return "{" + text + "}"
		}
	}
	return ""
}

// earliest returns a date before which nothing can match, or zero.
func earliest(t term, now int64) (at int64) {
	switch t := t.(type) {
	case dated:
		if t.since {
			at = t.limit(now)
		}
	case allOf:
		for _, each := range t {
			at = max(at, earliest(each, now))
		}
	case anyOf:
		for i, each := range t {
			if e := earliest(each, now); i == 0 || e < at {
				at = e
			}
		}
	}
	return at
}

func mentions(t term, id string) bool {
	in := func(each term) bool { return mentions(each, id) }
	switch t := t.(type) {
	case labelled:
		return t.id == id
	case anywhere:
		return true
	case not:
		return mentions(t.of, id)
	case allOf:
		return slices.ContainsFunc(t, in)
	case anyOf:
		return slices.ContainsFunc(t, in)
	}
	return false
}

// needsGoogle says that the ids and dates of the oldest mail cannot answer t.
func needsGoogle(t term) bool {
	switch t := t.(type) {
	case word, labelled, unanswerable:
		return true
	case not:
		return !notBinned(t) && needsGoogle(t.of)
	case allOf:
		return slices.ContainsFunc(t, needsGoogle)
	case anyOf:
		return slices.ContainsFunc(t, needsGoogle)
	}
	return false
}

// match is a term made ready for one moment.
type match func(m *mail, s state) bool

// asker returns the ids of the messages that Gmail finds for words.
type asker func(ctx context.Context, words string) (map[string]bool, error)

func compile(ctx context.Context, t term, now int64, ask asker, cannot func(string)) (match, error) {
	switch t := t.(type) {
	case word:
		found, err := ask(ctx, string(t))
		return func(m *mail, _ state) bool { return found[m.id] }, err
	case dated:
		limit := t.limit(now)
		return func(m *mail, _ state) bool { return m.stored >= limit == t.since }, nil
	case labelled:
		return func(_ *mail, s state) bool { return slices.Contains(s.labels, t.id) }, nil
	case anywhere:
		return func(*mail, state) bool { return true }, nil
	case unanswerable:
		cannot(string(t))
		return func(*mail, state) bool { return false }, nil
	case not:
		of, err := compile(ctx, t.of, now, ask, cannot)
		return func(m *mail, s state) bool { return !of(m, s) }, err
	case anyOf:
		if aboutMessage(t) {
			return compile(ctx, word(written(t, now)), now, ask, cannot)
		}
		parts, err := compileAll(ctx, t, now, ask, cannot)
		return func(m *mail, s state) bool {
			return slices.ContainsFunc(parts, func(part match) bool { return part(m, s) })
		}, err
	case allOf:
		// Words that stand together go to Gmail together. Without one to look
		// for, Gmail would list everything else, so it is asked the opposite.
		words, rest, looking := allOf{}, []term{}, false
		for _, each := range t {
			if !aboutMessage(each) {
				rest = append(rest, each)
				continue
			}
			words = append(words, each)
			if _, negative := each.(not); !negative {
				looking = true
			}
		}
		if len(words) > 0 && looking {
			rest = append(rest, word(strings.TrimSuffix(strings.TrimPrefix(written(words, now), "("), ")")))
		} else {
			rest = append(rest, words...)
		}
		parts, err := compileAll(ctx, rest, now, ask, cannot)
		return func(m *mail, s state) bool {
			return !slices.ContainsFunc(parts, func(part match) bool { return !part(m, s) })
		}, err
	}
	return nil, fmt.Errorf("unknown search term %T", t)
}

func compileAll(ctx context.Context, list []term, now int64, ask asker, cannot func(string)) (out []match, err error) {
	for _, each := range list {
		part, err := compile(ctx, each, now, ask, cannot)
		if err != nil {
			return nil, err
		}
		out = append(out, part)
	}
	return out, nil
}
