package memory

import (
	"cmp"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"kami/harness/clock"
)

const (
	indexFile = "index.md"
	logFile   = "log.md"
	maxNote   = 1 << 20
)

// cached is a note as it was in a file of this time and size.
type cached struct {
	changed time.Time
	size    int64
	read    time.Time
	note    Note
}

// scan reads the files that are new or were changed since the last time, and corrects
// the index if it is no longer right. People and programs edit the files as they like.
func (f *Folder) scan(root *os.Root) ([]Note, error) {
	seen := map[string]cached{}
	var problems []error
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if name == "." {
				return err
			}
			problems = append(problems, err)
			return nil
		}
		if name != "." && strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".md") || reserved(name) {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			problems = append(problems, err)
			return nil
		}
		// A file that was changed just before it was read may have been changed again
		// without a new time.
		if old, ok := f.cache[name]; ok && old.changed.Equal(info.ModTime()) && old.size == info.Size() && old.read.Sub(old.changed) > 2*time.Second {
			seen[name] = old
			return nil
		}
		now := time.Now()
		note, err := readNote(root, name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			problems = append(problems, err)
			note = Note{Path: name, Title: nameOf(name), Broken: true}
		}
		seen[name] = cached{info.ModTime(), info.Size(), now, note}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if f.Changed != nil && !maps.EqualFunc(f.cache, seen, func(a, b cached) bool { return a.note.Revision == b.note.Revision }) {
		f.Changed()
	}
	f.cache = seen
	notes := make([]Note, 0, len(seen))
	for _, each := range seen {
		notes = append(notes, each.note)
	}
	slices.SortFunc(notes, func(a, b Note) int {
		return cmp.Or(cmp.Compare(group(a.Path), group(b.Path)), cmp.Compare(a.Path, b.Path))
	})

	text := indexOf(notes)
	if old, err := readFile(root, indexFile); err != nil || string(old) != text {
		if err := writeFile(root, indexFile, []byte(text)); err != nil {
			problems = append(problems, err)
		} else {
			slog.Info("memory.index.rebuilt", "notes", len(notes))
		}
	}
	return notes, errors.Join(problems...)
}

// group is the heading of a note in the index: its folder, and for a topic the topic.
func group(name string) string {
	parts := strings.Split(path.Dir(name), "/")
	if parts[0] == "topics" && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

func indexOf(notes []Note) string {
	var out strings.Builder
	out.WriteString("---\nokf_version: \"0.3\"\ntitle: Kami's memory\n---\n\n# Kami's memory\n\nKami makes this list. Changes to it are lost; change the notes.\n")
	heading := ""
	for _, n := range notes {
		if next := group(n.Path); next != heading {
			heading = next
			if next == "." {
				next = "Without a folder"
			}
			out.WriteString("\n## " + next + "\n\n")
		}
		out.WriteString("- " + n.line() + "\n")
	}
	return out.String()
}

// line is a note in one line.
func (n Note) line() string {
	out := noteLink(n)
	if description := oneLine(n.Description); description != "" {
		out += ": " + description
	} else if n.Broken {
		out += ": the front matter of this file cannot be read"
	}
	if about := n.status(); about != "" {
		out += " (" + about + ")"
	}
	return out
}

func (n Note) status() string {
	return strings.TrimPrefix(strings.TrimSuffix(n.dates()+", "+n.State, ", "), ", ")
}

var labelEscapes = strings.NewReplacer("[", `\[`, "]", `\]`)

func oneLine(text string) string {
	return labelEscapes.Replace(strings.Join(strings.Fields(text), " "))
}

func noteLink(n Note) string { return "[" + oneLine(n.Title) + "](" + linkTo(indexFile, n.Path) + ")" }

var day = regexp.MustCompile(`(?m)^## `)

// record adds a line to log.md, under today and only once a day.
func (f *Folder) record(root *os.Root, line string) {
	err := f.changeLog(root, func(text string) string {
		heading := "## " + clock.Now().Format(time.DateOnly) + "\n\n"
		at := day.FindStringIndex(text)
		if at == nil {
			return strings.TrimRight(text, "\n") + "\n\n" + heading + "- " + line + "\n"
		}
		before, after := text[:at[0]], text[at[0]:]
		if rest, today := strings.CutPrefix(after, heading); today {
			lines, _, _ := strings.Cut(rest, "\n## ")
			if strings.Contains("\n"+lines, "\n- "+line+"\n") {
				return text
			}
			return before + heading + "- " + line + "\n" + rest
		}
		return before + heading + "- " + line + "\n\n" + after
	})
	if err != nil {
		slog.Warn("write the log of the memory", "error", err)
	}
}

func (f *Folder) changeLog(root *os.Root, change func(string) string) error {
	data, err := readFile(root, logFile)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = []byte(emptyLog), nil
	}
	if err != nil {
		return err
	}
	if text := change(string(data)); text != string(data) {
		return writeFile(root, logFile, []byte(text))
	}
	return nil
}
