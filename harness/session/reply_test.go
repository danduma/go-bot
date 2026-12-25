package sessionformat

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitReplyHidesOnlyItsMarkers(t *testing.T) {
	for _, test := range []struct {
		name, text string
		want       ReplyParts
	}{
		{"plain text", "Hello **there**.\n\n- one\n", ReplyParts{Text: "Hello **there**.\n\n- one\n"}},
		{"reaction on its own line", "[[react:🎉]]\n\nYou got it!", ReplyParts{Text: "You got it!", Reaction: "🎉"}},
		{"text on the marker's line", "[[react:🎉]] You got it!", ReplyParts{Text: "You got it!", Reaction: "🎉"}},
		{"indented code after the marker", "[[react:🎉]]\n    go run .", ReplyParts{Text: "    go run .", Reaction: "🎉"}},
		{"only a reaction", "[[react:❤️]]", ReplyParts{Reaction: "❤️"}},
		{"joined emoji", "[[react:👩🏽‍🚀]]\nUp we go", ReplyParts{Text: "Up we go", Reaction: "👩🏽‍🚀"}},
		{"flag", "[[react:🇵🇹]]\nLisbon", ReplyParts{Text: "Lisbon", Reaction: "🇵🇹"}},
		{"a word is not a reaction", "[[react:nice]]\nText", ReplyParts{Text: "[[react:nice]]\nText"}},
		{"two emojis are not one reaction", "[[react:🎉🎉]]\nText", ReplyParts{Text: "[[react:🎉🎉]]\nText"}},
		{"a marker further down is text", "Write this:\n[[react:🎉]]", ReplyParts{Text: "Write this:\n[[react:🎉]]"}},
		{"choices", "Which one?\n\n```replies\n- Train\n2. Plane\n\n* Stay home\n```\n", ReplyParts{Text: "Which one?", Options: []string{"Train", "Plane", "Stay home"}}},
		{"at most four choices", "?\n```replies\na\nb\nc\nd\ne\n```", ReplyParts{Text: "?", Options: []string{"a", "b", "c", "d"}}},
		{"both markers", "[[react:🚆]]\nWhich?\n```replies\nTrain\nBus\n```", ReplyParts{Text: "Which?", Reaction: "🚆", Options: []string{"Train", "Bus"}}},
		{"text after the block", "```replies\na\n```\nand more", ReplyParts{Text: "```replies\na\n```\nand more"}},
		{"cut off inside the block", "Which?\n```replies\nTrain", ReplyParts{Text: "Which?"}},
		{"cut off in the block's first line", "Which?\n```rep", ReplyParts{Text: "Which?"}},
		{"another code block", "Run:\n```sh\nls\n```", ReplyParts{Text: "Run:\n```sh\nls\n```"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := SplitReply(test.text); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("got %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestIsEmojiAcceptsExactlyOne(t *testing.T) {
	for _, value := range []string{"👍", "👍🏽", "❤️", "❤", "👨‍👩‍👧", "🏳️‍🌈", "🇵🇹", "1️⃣", "🏴󠁧󠁢󠁳󠁣󠁴󠁿", "✅"} {
		if !isEmoji(value) {
			t.Errorf("%q was refused", value)
		}
	}
	for _, value := range []string{"", "a", "1", "ok 👍", "👍👍", "🇵", "👍\n", "👨‍", "é", "\xff"} {
		if isEmoji(value) {
			t.Errorf("%q was accepted", value)
		}
	}
}

func TestAReplyIsHeldBackOnlyWhileItCanBeAReaction(t *testing.T) {
	for _, text := range []string{"", "\n", "[", "[[react", "[[react:", "[[react: 👩🏽‍🚀", "[[react:🎉]", "[[react:🎉]]", "[[react:🎉]]\n\n"} {
		if !MayBeReaction(text) {
			t.Errorf("%q was not held back", text)
		}
	}
	for _, text := range []string{"Hi", "[1] First", "[[link]]", "[[react:🎉]]\nYou", "[[react:" + strings.Repeat("a", maxReactionBytes+1)} {
		if MayBeReaction(text) {
			t.Errorf("%q was held back", text)
		}
	}
}
