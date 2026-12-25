package memory

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"
)

// Note is one Markdown file of the folder, with its front matter. When it is given to
// Save, an empty field stays as it is in the file.
type Note struct {
	Path string // from the folder, such as people/anna.md
	// Place is the folder for a new note without a Path: me, people or topics/travel.
	Place string

	Type, Title, Description, State, Kind string
	// Starts and Ends are dates such as 2027-03-12, or times such as 2027-03-12T10:00.
	Starts, Ends string
	// Body is everything after the front matter.
	Body string
	// Add is a paragraph for Save to put after the body.
	Add string
	// Revision names the text that was read. Save returns ErrChanged if there is a newer one.
	Revision string
	// Broken is a note whose front matter cannot be read. Its Body is the whole file.
	Broken bool

	head  string // the front matter as it was written, with its two lines of dashes
	front *yaml.Node
}

// These keys have a field, or are filled in by the Host. All others are kept as they are.
const (
	keyType, keyTitle, keyDescription = "type", "title", "description"
	keyState, keyKind                 = "x-state", "x-kind"
	keyStarts, keyEnds                = "x-starts", "x-ends"
	keyCreated, keyGenerated          = "x-created", "generated"
	keySources                        = "sources"
)

func (n *Note) fields() map[string]*string {
	return map[string]*string{keyType: &n.Type, keyTitle: &n.Title, keyDescription: &n.Description,
		keyState: &n.State, keyKind: &n.Kind, keyStarts: &n.Starts, keyEnds: &n.Ends}
}

var frontMatter = regexp.MustCompile(`(?s)\A---[ \t]*\r?\n(.*?\r?\n)??---[ \t]*(?:\r?\n|\z)`)

// ParseNote never fails: people write these files too, and what they wrote must be found.
func ParseNote(name string, data []byte) Note {
	n := Note{Path: name, Revision: revisionOf(data)}
	broken := func() Note {
		n.Broken, n.Body, n.Title = true, strings.ToValidUTF8(string(data), "\uFFFD"), nameOf(name)
		return n
	}
	if !utf8.Valid(data) {
		return broken()
	}
	n.Body = string(data)
	if bytes.HasPrefix(data, []byte("---\n")) || bytes.HasPrefix(data, []byte("---\r\n")) {
		found := frontMatter.FindStringSubmatchIndex(n.Body)
		if found == nil {
			return broken()
		}
		var document yaml.Node
		if found[2] >= 0 {
			if yaml.Unmarshal([]byte(n.Body[found[2]:found[3]]), &document) != nil {
				return broken()
			}
		}
		if len(document.Content) > 0 {
			// Decoding finds what the parser lets through, such as a key that is there twice.
			if n.front = document.Content[0]; n.front.Kind != yaml.MappingNode || n.front.Decode(&map[string]any{}) != nil {
				n.front = nil
				return broken()
			}
		}
		n.head, n.Body = n.Body[:found[1]], n.Body[found[1]:]
	}
	for key, field := range n.fields() {
		if value := n.value(key); value != nil && value.Kind == yaml.ScalarNode && value.Tag != "!!null" {
			*field = value.Value
		}
	}
	if n.Title == "" {
		n.Title = nameOf(name)
	}
	return n
}

// Bytes is the file. Front matter that was not changed is as it was written.
func (n Note) Bytes() []byte { return []byte(n.head + n.Body) }

// Text is the body without the heading that repeats the title.
func (n Note) Text() string {
	text := strings.TrimSpace(strings.ReplaceAll(n.Body, "\r\n", "\n"))
	if first, rest, _ := strings.Cut(text, "\n"); strings.HasPrefix(first, "# ") {
		text = strings.TrimSpace(rest)
	}
	return text
}

func (n *Note) value(key string) *yaml.Node {
	if n.front == nil {
		return nil
	}
	for i := 0; i+1 < len(n.front.Content); i += 2 {
		if n.front.Content[i].Value == key {
			return n.front.Content[i+1]
		}
	}
	return nil
}

// Key is the text of one key of the front matter, or empty.
func (n Note) Key(key string) string {
	if value := n.value(key); value != nil && value.Kind == yaml.ScalarNode && value.Tag != "!!null" {
		return strings.TrimSpace(value.Value)
	}
	return ""
}

// Set changes one key of the front matter. A nil value removes it.
func (n *Note) Set(key string, value any) error {
	if n.front == nil {
		n.front = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	node := &yaml.Node{}
	if value != nil {
		if err := node.Encode(value); err != nil {
			return err
		}
	}
	rows := n.front.Content
	at := len(rows)
	for i := 0; i+1 < len(rows); i += 2 {
		if rows[i].Value == key {
			at = i
		}
	}
	switch {
	case value == nil && at < len(rows):
		n.front.Content = append(rows[:at:at], rows[at+2:]...)
	case value == nil:
		return nil
	case at < len(rows):
		node.LineComment = rows[at+1].LineComment
		rows[at+1] = node
	default:
		n.front.Content = append(rows, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, node)
	}
	if field := n.fields()[key]; field != nil {
		*field = node.Value
	}
	var out bytes.Buffer
	out.WriteString("---\n")
	if len(n.front.Content) > 0 {
		encoder := yaml.NewEncoder(&out)
		encoder.SetIndent(2)
		if err := encoder.Encode(n.front); err != nil {
			return err
		}
	}
	out.WriteString("---\n")
	n.head = out.String()
	return nil
}

func revisionOf(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func nameOf(file string) string { return strings.TrimSuffix(path.Base(file), ".md") }

// slug makes a file name of a title. Letters of every script stay, because a name
// such as 日本の旅 has no others.
func slug(title string) string {
	var out strings.Builder
	gap := false
	for _, r := range norm.NFC.String(strings.ToLower(title)) {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) {
			gap = out.Len() > 0
			continue
		}
		if out.Len() > 80 {
			break
		}
		if gap {
			out.WriteByte('-')
			gap = false
		}
		out.WriteRune(r)
	}
	if out.Len() == 0 {
		return "note"
	}
	return out.String()
}

var (
	label    = regexp.MustCompile(`!?\[((?:\\.|[^\[\]\\])*)\]\([^)\s]*\)`)
	sentence = regexp.MustCompile(`[.!?]["')\]]*(?:\s|$)|[。！？]`)
	marker   = regexp.MustCompile(`^(?:#+|[-*+>]|\d+[.)])[ \t]+`)
)

// summary is how a text begins, for the index: as many whole sentences of its first
// paragraph as fit in a line.
func summary(text string) string {
	for paragraph := range strings.SplitSeq(text, "\n\n") {
		paragraph = strings.TrimSpace(paragraph)
		if paragraph == "" || strings.HasPrefix(paragraph, "#") && !strings.Contains(paragraph, "\n") {
			continue
		}
		line := strings.Join(strings.Fields(label.ReplaceAllString(marker.ReplaceAllString(paragraph, ""), "$1")), " ")
		letters := []rune(line)
		if len(letters) <= summaryLength {
			return line
		}
		line = string(letters[:summaryLength])
		if ends := sentence.FindAllStringIndex(line+"x", -1); len(ends) > 0 {
			return strings.TrimSpace(line[:min(len(line), ends[len(ends)-1][1])])
		}
		return line + "…"
	}
	return ""
}

const summaryLength = 200

func known(key string) bool {
	return (&Note{}).fields()[key] != nil || key == keyCreated || key == keyGenerated || key == keySources
}

func same(a, b *yaml.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	first, err := yaml.Marshal(a)
	second, other := yaml.Marshal(b)
	return err == nil && other == nil && bytes.Equal(first, second)
}

// inline is a value of the front matter in one line.
func inline(value *yaml.Node) (string, error) {
	if value.Kind == yaml.ScalarNode {
		return value.Value, nil
	}
	flat := *value
	flat.Style = yaml.FlowStyle
	out, err := yaml.Marshal(&flat)
	return strings.TrimSpace(string(out)), err
}

// takeSources adds where another note was heard, in whatever way that is written.
func (n *Note) takeSources(from Note) (bool, error) {
	rows := func(value *yaml.Node) []*yaml.Node {
		switch {
		case value == nil || value.Tag == "!!null":
			return nil
		case value.Kind == yaml.SequenceNode:
			return value.Content
		}
		return []*yaml.Node{value}
	}
	mine := rows(n.value(keySources))
	all := slices.Clone(mine)
	for _, row := range rows(from.value(keySources)) {
		if !slices.ContainsFunc(all, func(old *yaml.Node) bool { return same(old, row) }) {
			all = append(all, row)
		}
	}
	if len(all) == len(mine) {
		return false, nil
	}
	return true, n.Set(keySources, &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: all})
}
