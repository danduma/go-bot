package memory

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"strings"
)

// OwnerEdit is a note as its owner wrote it on the Memory page.
type OwnerEdit struct {
	// Text takes the place of everything below the heading. It may be empty.
	Text        string
	Description string
	// Title is only for a note that is not there. A note keeps the title it has.
	Title string
	// Revision names the text that was read. Without one the note must not exist yet.
	Revision string
}

// Path gives the path of a note in the form that the index has, or an error if no note
// can be there.
func (f *Folder) Path(name string) (string, error) { return f.clean(name) }

// Fixed tells whether other parts look for the note, so that it stays when it is empty.
func Fixed(name string) bool { return fixed(name) }

// Edit saves the owner's edit and returns the note as it is then. The error is ErrChanged
// if the text that the owner read is not the saved one any more, and fs.ErrNotExist if
// the note is gone.
func (f *Folder) Edit(ctx context.Context, name string, edit OwnerEdit) (saved Note, err error) {
	if name, err = f.clean(name); err != nil {
		return Note{}, err
	}
	text := strings.TrimSpace(strings.ReplaceAll(edit.Text, "\r\n", "\n"))
	description := strings.TrimSpace(edit.Description)
	f.mu.Lock()
	defer f.mu.Unlock()
	err = f.with(func(root *os.Root) error {
		changed, err := f.edit(ctx, root, name, func(note *Note, exists bool) (bool, error) {
			switch {
			case exists && note.Revision != edit.Revision:
				return false, ErrChanged
			case !exists && edit.Revision != "":
				return false, fs.ErrNotExist
			case exists && note.Broken:
				// The owner saw the whole file, with the lines that cannot be read, to correct them.
				*note = ParseNote(name, []byte(text+"\n"))
				return true, nil
			case exists && note.Text() == text && note.Description == description:
				return false, nil
			}
			next := Note{Title: strings.TrimSpace(edit.Title)}
			if exists {
				next.Title = ""
			}
			// Never empty, so an empty text takes the old one's place too.
			next.Body = "# " + cmp.Or(note.Title, next.Title, nameOf(name)) + "\n\n" + text
			if first, _, _ := strings.Cut(strings.TrimSpace(note.Body), "\n"); strings.HasPrefix(first, "# ") {
				next.Body = strings.TrimSpace(first) + "\n\n" + text
			}
			cleared := false
			if description != note.Description {
				// Without one of its own a note is described by how its text begins.
				if next.Description = description; description == "" {
					cleared = true
					if err := note.Set(keyDescription, nil); err != nil {
						return false, err
					}
				}
			}
			changed, err := note.apply(next, ownerEdit, !exists)
			return changed || cleared, err
		})
		if err != nil {
			return err
		}
		if saved, err = readNote(root, name); err != nil {
			return err
		}
		if changed {
			f.record(root, "The owner changed "+noteLink(saved))
			slog.Info("memory.saved", "path", name, "by", ownerEdit.By)
		}
		if _, err := f.scan(root); err != nil { // The note is saved; another file cannot be read.
			slog.Warn("read the memory", "error", err)
		}
		return nil
	})
	return saved, err
}

// Delete removes the note that the owner looked at. The error is ErrChanged if it says
// something else by now. One that is gone already is fine.
func (f *Folder) Delete(ctx context.Context, name, revision string) error {
	cuts, err := f.PreviewForget(name, nil)
	if err != nil && len(cuts) == 0 {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	// Read after the preview, so a change between the two is noticed here and a later one
	// by what was approved.
	if note, err := f.Read(name); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	} else if note.Revision != revision {
		return ErrChanged
	}
	if _, err = f.ForgetApproved(ctx, name, nil, cuts); err == nil {
		return nil
	}
	if _, readErr := f.Read(name); errors.Is(readErr, fs.ErrNotExist) {
		slog.Warn("tidy the memory after a note was deleted", "error", err) // Another file cannot be read, for example.
		return nil
	}
	return err
}
