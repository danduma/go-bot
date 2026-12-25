package memory

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Forgotten is what was removed, and where.
type Forgotten struct {
	Paths []string
	Texts []string
}

// NoteCut is what forgetting removes from one note, word for word.
type NoteCut struct {
	Path  string   `json:"path"`
	Title string   `json:"title"`
	Whole bool     `json:"whole,omitempty"` // The note goes, not only some sentences.
	Texts []string `json:"texts"`
}

// errNotApproved stops a change of a note that says more than what was approved.
var errNotApproved = errors.New("the note has more to remove than was approved")

// PreviewForget tells what Forget would remove from the notes and changes nothing.
func (f *Folder) PreviewForget(name string, phrases []string) (cuts []NoteCut, err error) {
	name, phrase, err := f.toForget(name, phrases)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	err = f.with(func(root *os.Root) error {
		cuts, err = f.forgetPlan(root, name, phrase)
		return err
	})
	return cuts, err
}

// Forget removes a note, or with phrases every sentence that holds one of them: in the
// note at the path, or in all notes if there is no path. A note goes as a whole if its
// title holds a phrase or nothing else is left of it.
func (f *Folder) Forget(ctx context.Context, name string, phrases []string) (Forgotten, error) {
	return f.forget(ctx, name, phrases, nil)
}

// ForgetApproved is Forget for no more than the cuts that the owner saw. If a note has
// something else to remove by now, nothing is changed and the error is ErrChanged.
// What is gone already is fine.
func (f *Folder) ForgetApproved(ctx context.Context, name string, phrases []string, cuts []NoteCut) (Forgotten, error) {
	return f.forget(ctx, name, phrases, func(now NoteCut) bool { return now.approvedBy(cuts) })
}

func (f *Folder) toForget(name string, phrases []string) (string, *regexp.Regexp, error) {
	phrase := phrasesPattern(phrases)
	if name == "" && phrase == nil {
		return "", nil, errors.New("say which note or which phrases to forget")
	}
	if name == "" {
		return "", phrase, nil
	}
	name, err := f.clean(name)
	return name, phrase, err
}

// forgetPlan looks at every note without changing one. The lock is held.
func (f *Folder) forgetPlan(root *os.Root, name string, phrase *regexp.Regexp) ([]NoteCut, error) {
	if name != "" {
		if _, err := root.Lstat(name); err != nil {
			return nil, err
		}
	}
	notes, err := f.scan(root)
	var cuts []NoteCut
	for _, each := range notes {
		if name != "" && each.Path != name {
			continue
		}
		note, readErr := readNote(root, each.Path)
		if errors.Is(readErr, fs.ErrNotExist) {
			continue
		}
		if readErr != nil {
			err = errors.Join(err, readErr)
			continue
		}
		cut, cutErr := note.forget(phrase)
		err = errors.Join(err, cutErr)
		if len(cut.Texts) > 0 {
			cuts = append(cuts, cut)
		}
	}
	return cuts, err
}

// forget takes the phrases out of a note and tells what went. The note is not changed
// if it has to go as a whole.
func (n *Note) forget(phrase *regexp.Regexp) (NoteCut, error) {
	gone := NoteCut{Path: n.Path, Title: n.Title}
	isTopic := path.Base(n.Path) == "topic.md" // It ties a topic to its chat, so its sentences go but it stays.
	all := func() NoteCut {
		gone.Whole, gone.Texts = true, []string{strings.TrimSpace(n.Title + "\n" + n.Description + "\n\n" + n.Text())}
		return gone
	}
	if phrase == nil || phrase.MatchString(n.Title) && !isTopic {
		return all(), nil
	}
	next := *n
	next.head, next.front = n.head, nil
	if n.front != nil { // Set changes the tree, which the unchanged note still has.
		front := *n.front
		front.Content = slices.Clone(front.Content)
		next.front = &front
	}
	next.Body, gone.Texts = cut(n.Body, phrase)
	if isTopic { // Its name is the owner's, and it is not a sentence about anything.
		heading := "# " + n.Title
		if at := slices.Index(gone.Texts, heading); at >= 0 && strings.HasPrefix(strings.TrimSpace(n.Body), heading) {
			gone.Texts = slices.Delete(gone.Texts, at, at+1)
			next.Body = "\n" + heading + "\n\n" + strings.TrimLeft(next.Body, "\r\n")
		}
	}
	if !n.Broken {
		if err := next.forgetFront(phrase, &gone, summary(n.Text())); err != nil {
			return gone, err
		}
	}
	if len(gone.Texts) == 0 {
		return gone, nil
	}
	next.Body = strings.TrimRight(next.Body, "\r\n") + "\n"
	if next.Text() == "" && !fixed(n.Path) {
		return all(), nil
	}
	*n = next
	return gone, nil
}

// forgetFront takes the phrases out of the front matter, which programs and models read.
// before is the summary of the text as it was. A description that only repeats it is
// not shown, or forgetting one sentence would change what is approved for another.
func (n *Note) forgetFront(phrase *regexp.Regexp, gone *NoteCut, before string) error {
	if phrase.MatchString(n.Description) {
		if n.Description != before || len(gone.Texts) == 0 {
			gone.Texts = append(gone.Texts, n.Description)
		}
		if err := n.Set(keyDescription, orNil(summary(n.Text()))); err != nil {
			return err
		}
	}
	if n.front == nil {
		return nil
	}
	// Only keys that hold text that Kami does not need. Set replaces the rows.
	for _, row := range slices.Collect(slices.Chunk(n.front.Content, 2)) {
		key, value := row[0].Value, row[1]
		if n.fields()[key] != nil {
			continue
		}
		text := value.Value
		if value.Kind != yaml.ScalarNode {
			raw, err := yaml.Marshal(value)
			if err != nil {
				return err
			}
			text = strings.TrimSpace(string(raw))
		}
		if !phrase.MatchString(text) {
			continue
		}
		var sources []map[string]any
		if key == keySources && value.Decode(&sources) == nil {
			// Where a note was heard stays; only what the chat was called goes.
			for _, source := range sources {
				if title, _ := source["title"].(string); phrase.MatchString(title) {
					gone.Texts = append(gone.Texts, title)
					delete(source, "title")
				}
			}
			if err := n.Set(key, sources); err != nil {
				return err
			}
			continue
		}
		gone.Texts = append(gone.Texts, text)
		if err := n.Set(key, nil); err != nil {
			return err
		}
	}
	return nil
}

func (f *Folder) forget(ctx context.Context, name string, phrases []string, approved func(NoteCut) bool) (gone Forgotten, err error) {
	name, phrase, err := f.toForget(name, phrases)
	if err != nil {
		return gone, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	err = f.with(func(root *os.Root) error {
		plan, err := f.forgetPlan(root, name, phrase)
		if approved != nil {
			if name != "" && errors.Is(err, fs.ErrNotExist) {
				err = nil // Somebody deleted it already.
			}
			if slices.ContainsFunc(plan, func(c NoteCut) bool { return !approved(c) }) {
				return ErrChanged
			}
		}
		if plan == nil && err != nil {
			return err
		}
		var deleted []string
		for _, planned := range plan {
			var cut NoteCut
			changed, editErr := f.edit(ctx, root, planned.Path, func(note *Note, exists bool) (bool, error) {
				cut = NoteCut{}
				if !exists {
					return false, nil
				}
				var err error
				if cut, err = note.forget(phrase); err != nil {
					return false, err
				}
				if approved != nil && len(cut.Texts) > 0 && !approved(cut) {
					return false, errNotApproved // Written by another program just now.
				}
				return len(cut.Texts) > 0 && !cut.Whole, nil
			})
			if editErr == nil && cut.Whole {
				if keep, ok := always[cut.Path]; ok {
					editErr = writeFile(root, cut.Path, blank(keep))
				} else if editErr = root.Remove(cut.Path); editErr == nil {
					editErr = syncFolder(root, path.Dir(cut.Path))
					deleted = append(deleted, cut.Path)
				}
				changed = editErr == nil
			}
			err = errors.Join(err, editErr)
			if changed {
				gone.Paths, gone.Texts = append(gone.Paths, cut.Path), append(gone.Texts, cut.Texts...)
			}
		}
		err = errors.Join(err, f.dropDeleted(ctx, root, deleted), f.forgetLog(root, phrase, deleted))
		if len(gone.Paths) == 0 {
			return err
		}
		f.record(root, "Forgot something that the owner no longer wants kept")
		_, scanErr := f.scan(root)
		slog.Info("memory.forgotten", "notes", len(gone.Paths))
		return errors.Join(err, scanErr)
	})
	return gone, err
}

// dropDeleted takes away the links to notes that are gone, and the clashes with them.
func (f *Folder) dropDeleted(ctx context.Context, root *os.Root, deleted []string) error {
	if len(deleted) == 0 {
		return nil
	}
	notes, err := f.scan(root)
	for _, each := range notes {
		_, editErr := f.edit(ctx, root, each.Path, func(note *Note, exists bool) (bool, error) {
			text := note.Body
			for _, lost := range deleted {
				text = unlink(text, note.Path, lost)
			}
			changed := exists && text != note.Body
			note.Body = text
			return changed, nil
		})
		err = errors.Join(err, editErr)
	}
	return errors.Join(err, f.changeState(func(s *state) {
		for _, lost := range deleted { // The next upkeep would name the note, and the path can say it all.
			delete(s.Upkept, lost)
			delete(s.Summaries, lost)
			delete(f.run, lost)
		}
		s.Raised = slices.DeleteFunc(s.Raised, func(each raised) bool {
			return slices.Contains(deleted, each.A) || slices.Contains(deleted, each.B)
		})
	}))
}

// forgetLog drops lines of the log. It names notes by their title, which can be what
// has to be forgotten, also when that note is gone or has another title by now.
func (f *Folder) forgetLog(root *os.Root, phrase *regexp.Regexp, deleted []string) error {
	return f.changeLog(root, func(text string) string {
		var kept []string
		for line := range strings.SplitSeq(text, "\n") {
			drop := phrase != nil && phrase.MatchString(line)
			for _, lost := range deleted {
				drop = drop || unlink(line, logFile, lost) != line
			}
			if !drop {
				kept = append(kept, line)
			}
		}
		return strings.Join(kept, "\n")
	})
}
