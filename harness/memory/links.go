package memory

import (
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Links in code are text about links, so they are matched first and left alone.
var (
	links  = regexp.MustCompile("(?s)```.*?```|`[^`\n]*`|\\]\\(([^)\\s]+)\\)")
	linked = regexp.MustCompile("(?s)```.*?```|`[^`\n]*`|\\[((?:\\\\.|[^\\[\\]\\\\])*)\\]\\(([^)\\s]+)\\)")
	scheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
)

// target finds which file of the folder a link in the given file leads to.
func target(file, link string) (name, anchor string, ok bool) {
	if scheme.MatchString(link) || strings.HasPrefix(link, "#") || strings.HasPrefix(link, "//") {
		return "", "", false
	}
	name, anchor, found := strings.Cut(link, "#")
	if found {
		anchor = "#" + anchor
	}
	if plain, err := url.PathUnescape(name); err == nil {
		name = plain
	}
	if strings.HasPrefix(name, "/") {
		return path.Clean(name[1:]), anchor, true
	}
	return path.Join(path.Dir(file), name), anchor, true
}

var linkEscapes = strings.NewReplacer("%", "%25", " ", "%20", "(", "%28", ")", "%29", "#", "%23")

func linkTo(file, name string) string {
	relative, err := filepath.Rel(path.Dir(file), name)
	if err != nil {
		relative = "/" + name
	}
	return linkEscapes.Replace(filepath.ToSlash(relative))
}

// relink corrects the links in a file after a note was moved. The file itself was at
// the path `was`, which differs from `file` only for that note.
func relink(text, was, file, moved, now string) string {
	return replaceMatches(links, text, func(groups []string) string {
		if groups[1] == "" {
			return groups[0]
		}
		name, anchor, ok := target(was, groups[1])
		if !ok || name != moved && was == file {
			return groups[0]
		}
		if name == moved {
			name = now
		}
		return "](" + linkTo(file, name) + anchor + ")"
	})
}

// unlink leaves only the words of the links that lead to a note.
func unlink(text, file, gone string) string {
	return replaceMatches(linked, text, func(groups []string) string {
		if name, _, ok := target(file, groups[2]); groups[2] != "" && ok && name == gone {
			return groups[1]
		}
		return groups[0]
	})
}

func replaceMatches(pattern *regexp.Regexp, text string, with func(groups []string) string) string {
	var out strings.Builder
	last := 0
	for _, at := range pattern.FindAllStringSubmatchIndex(text, -1) {
		groups := make([]string, len(at)/2)
		for i := range groups {
			if at[2*i] >= 0 {
				groups[i] = text[at[2*i]:at[2*i+1]]
			}
		}
		out.WriteString(text[last:at[0]] + with(groups))
		last = at[1]
	}
	return out.String() + text[last:]
}
