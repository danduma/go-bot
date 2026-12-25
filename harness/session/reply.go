package sessionformat

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// ReplyParts is one of Kami's messages without its hidden markers. The log
// keeps the message as the model wrote it, so everything that shows, reads out,
// copies, sends or searches the text takes it from here.
type ReplyParts struct {
	Text string
	// Reaction is the emoji Kami put on the message it answers.
	Reaction string
	// Options are the one-tap answers offered below the message.
	Options []string
}

const (
	maxReplyOptions = 4
	reactionOpening = "[[react:"
	// The longest emojis, joined families with skin tones, take about 40 bytes.
	maxReactionBytes = 64
)

var (
	// The rest of the line, or the blank lines below, belong to the marker.
	reactionMarker = regexp.MustCompile(`^\s*\[\[react:\s*([^\]\n]+?)\s*\]\](?:(?:[ \t\r]*\n)+|[ \t]+)?`)
	optionsStart   = regexp.MustCompile("^\\s*```replies\\s*$")
	optionsEnd     = regexp.MustCompile("^\\s*```\\s*$")
	// A reply that was cut off can end inside the first line of the block.
	optionsCutOff = regexp.MustCompile("\\n\\s*```r(?:e(?:p(?:l(?:ie?)?)?)?)?$")
	optionBullet  = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)])\s+`)
)

// SplitReply reads the two markers a reply may carry: "[[react:🎉]]" at its
// start and a fenced "replies" block at its end. Anything that is not exactly
// a marker stays in the text. The options follow splitReplies in
// frontend/src/chat/replies.ts.
func SplitReply(text string) ReplyParts {
	var parts ReplyParts
	parts.Reaction, text = SplitReaction(text)
	parts.Text, parts.Options = splitOptions(text)
	return parts
}

// SplitReaction takes only the reaction off the start of a reply. Clients that
// draw the options themselves still need their block.
func SplitReaction(text string) (emoji, rest string) {
	if match := reactionMarker.FindStringSubmatch(text); match != nil && isEmoji(match[1]) {
		return match[1], text[len(match[0]):]
	}
	return "", text
}

// MayBeReaction reports whether the start of a reply that is still being
// written can turn out to be a reaction, or the space below one.
func MayBeReaction(text string) bool {
	text = strings.TrimLeftFunc(text, unicode.IsSpace)
	if len(text) < len(reactionOpening) {
		return strings.HasPrefix(reactionOpening, text)
	}
	inside, found := strings.CutPrefix(text, reactionOpening)
	if !found {
		return false
	}
	if _, after, closed := strings.Cut(inside, "]]"); closed {
		return strings.TrimSpace(after) == ""
	}
	return len(inside) <= maxReactionBytes
}

func splitOptions(text string) (string, []string) {
	if cut := optionsCutOff.FindStringIndex(text); cut != nil {
		text = text[:cut[0]]
	}
	lines := strings.Split(text, "\n")
	start := len(lines) - 1
	for start >= 0 && !optionsStart.MatchString(lines[start]) {
		start--
	}
	if start < 0 {
		return text, nil
	}
	shown := strings.TrimRightFunc(strings.Join(lines[:start], "\n"), unicode.IsSpace)
	rest := lines[start+1:]
	end := slices.IndexFunc(rest, optionsEnd.MatchString)
	if end < 0 {
		return shown, nil
	}
	if strings.TrimSpace(strings.Join(rest[end+1:], "")) != "" {
		return text, nil
	}
	var options []string
	for _, line := range rest[:end] {
		option := strings.TrimSpace(optionBullet.ReplaceAllString(line, ""))
		if option != "" && len(options) < maxReplyOptions {
			options = append(options, option)
		}
	}
	return shown, options
}

const (
	emojiJoiner    = 0x200d
	emojiVariation = 0xfe0f
	emojiKeycap    = 0x20e3
)

// isEmoji reports whether the text is one emoji and nothing else. One emoji can
// be several characters: a flag, a keycap, a skin tone or a joined family.
func isEmoji(text string) bool {
	runes := []rune(text)
	if len(runes) == 2 && isRegionalIndicator(runes[0]) && isRegionalIndicator(runes[1]) {
		return true
	}
	if len(runes) > 1 && strings.ContainsRune("0123456789#*", runes[0]) {
		rest := runes[1:]
		if rest[0] == emojiVariation {
			rest = rest[1:]
		}
		return len(rest) == 1 && rest[0] == emojiKeycap
	}
	for i := 0; i < len(runes); i++ {
		if !isPictograph(runes[i]) {
			return false
		}
		i++
		for i < len(runes) && (runes[i] == emojiVariation || runes[i] >= 0x1f3fb && runes[i] <= 0x1f3ff || runes[i] >= 0xe0020 && runes[i] <= 0xe007f) {
			i++
		}
		if i == len(runes) {
			return true
		}
		if runes[i] != emojiJoiner {
			return false
		}
	}
	return false
}

func isRegionalIndicator(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

func isPictograph(r rune) bool {
	switch {
	case isRegionalIndicator(r):
		return false
	case r >= 0x1f000 && r <= 0x1faff,
		r >= 0x2190 && r <= 0x21ff, r >= 0x2300 && r <= 0x23ff,
		r >= 0x25a0 && r <= 0x27bf, r >= 0x2900 && r <= 0x297f, r >= 0x2b00 && r <= 0x2bff:
		return true
	}
	return strings.ContainsRune("©®‼⁉™ℹⓂ〰〽㊗㊙", r)
}
