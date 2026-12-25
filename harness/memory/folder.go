// Package memory keeps what Kami knows as a folder of Markdown notes in the Open
// Knowledge Format, which the owner, any editor and any program can read and change.
package memory

import (
	"cmp"
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"kami/harness/clock"
	"kami/harness/failure"
	"kami/internal/durablefs"
)

const (
	CorePath        = "me/core.md"
	PreferencesPath = "me/preferences.md"

	emptyLog = "# Changes\n"
)

//go:embed guide.md
var guide []byte

// ErrChanged reports an edit of a text that is no longer the saved one.
var ErrChanged = errors.New("memory changed")

// ErrStorage reports that memory could not be read or written.
var ErrStorage = errors.New("memory storage is unavailable")

// errRaced asks edit to start over, because the file changed while it worked.
var errRaced = errors.New("the file changed meanwhile")

// Folder is the memory of one account. The files are the truth.
type Folder struct {
	// State is the file for the clashes that were told already. Without it they are
	// known until the program ends.
	State string

	root  string
	mu    sync.Mutex
	cache map[string]cached
	state state // only without the file

	beforeRename func() // for tests
}

func NewFolder(root string) *Folder { return &Folder{root: root} }

// Root is where the folder is.
func (f *Folder) Root() string { return f.root }

// Source says who wrote something and where it was heard.
type Source struct {
	By       string // such as kami/<model>
	Resource string // such as kami-session:<uuid>#<message seq>
	Title    string
	// Zone is the owner's, for dates that name none. Without it the last known one holds.
	Zone *time.Location
	// Calendar is what this conversation may see of the owner's calendar.
	Calendar Calendar
}

// ownerEdit is for what the owner writes in the settings.
var ownerEdit = Source{By: "owner"}

// always are the notes that enter every turn, so they are always there.
var always = map[string]Note{
	CorePath:        {Path: CorePath, Type: "Profile", Title: "About you", Description: "Name, language, home, health and safety facts."},
	PreferencesPath: {Path: PreferencesPath, Type: "Preference", Title: "Preferences everywhere", Description: "What to do and what not to do, everywhere."},
}

// Prepare makes what is missing in the folder and changes nothing that is there.
func (f *Folder) Prepare() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.with(func(root *os.Root) error {
		files := map[string][]byte{"AGENTS.md": guide, "CLAUDE.md": []byte("@AGENTS.md\n"), logFile: []byte(emptyLog)}
		for name, note := range always {
			files[name] = blank(note)
		}
		for name, data := range files {
			if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
				err = writeFile(root, name, data)
				if err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		}
		_, err := f.scan(root)
		return err
	})
}

func blank(n Note) []byte {
	n.Body = ""
	fresh := Note{Path: n.Path}
	_, _ = fresh.apply(n, Source{By: "kami"}, true)
	return fresh.Bytes()
}

func (f *Folder) with(do func(root *os.Root) error) error {
	if err := durablefs.EnsureDirectory(f.root); err != nil {
		return err
	}
	root, err := os.OpenRoot(f.root)
	if err != nil {
		return err
	}
	return errors.Join(do(root), root.Close())
}

// Read returns a note as it is now.
func (f *Folder) Read(name string) (note Note, err error) {
	if name, err = f.clean(name); err != nil {
		return Note{}, err
	}
	err = f.with(func(root *os.Root) error {
		note, err = readNote(root, name)
		return err
	})
	return note, err
}

// Notes lists all notes by folder. Files that cannot be read are in it by name, and
// the error tells about them.
func (f *Folder) Notes() (notes []Note, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	err = f.with(func(root *os.Root) error {
		notes, err = f.scan(root)
		return err
	})
	return notes, err
}

// Save writes a new note, or changes the note at its Path. The empty fields of a note
// that is there already stay as they are, and so do all keys that Kami does not know.
func (f *Folder) Save(ctx context.Context, n Note, source Source) (saved string, clashes []Clash, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	zone := f.zoneOf(source)
	err = f.with(func(root *os.Root) error {
		create := false
		if saved, create, err = f.place(root, &n); err != nil {
			return err
		}
		changed, err := f.edit(ctx, root, saved, func(note *Note, exists bool) (bool, error) {
			if create && exists {
				return false, errRaced
			}
			if n.Revision != "" && n.Revision != note.Revision {
				return false, ErrChanged
			}
			if n.Starts != "" || n.Ends != "" {
				// A change may give only one of the dates, and the other one stays.
				ends := cmp.Or(n.Ends, note.Ends)
				if _, _, err := (Note{Starts: cmp.Or(n.Starts, note.Starts, ends), Ends: ends}).span(zone); err != nil {
					return false, err
				}
			}
			if !exists && n.Title == "" {
				n.Title = nameOf(saved)
			}
			return note.apply(n, source, !exists)
		})
		if errors.Is(err, errRaced) {
			return fmt.Errorf("%s was made by another program at this moment; save again", saved)
		} else if err != nil {
			return err
		}
		note, err := readNote(root, saved)
		if err != nil {
			return err
		}
		if changed {
			f.record(root, "Saved "+noteLink(note))
			slog.Info("memory.saved", "path", saved)
		}
		notes, err := f.scan(root)
		if err != nil {
			slog.Warn("read the memory", "error", err)
		}
		if isCommitment(note) {
			clashes, err = f.newClashes(ctx, note, notes, source.Calendar, zone)
			if err != nil {
				// The note is saved, so this is no reason to save it again.
				slog.Error("look for clashes", "path", saved, "error", err)
				failure.Report(ctx, err, "looking for clashes with %s", saved)
			}
			for _, clash := range clashes {
				slog.Info("memory.clash.found", "a", clash.A, "b", clash.B)
			}
		}
		return nil
	})
	return saved, clashes, err
}

// place decides which file a note belongs in, and whether that is a new one.
func (f *Folder) place(root *os.Root, n *Note) (name string, create bool, err error) {
	if n.Path != "" {
		name, err = f.clean(n.Path)
		return name, false, err
	}
	place := strings.Trim(strings.TrimPrefix(filepath.ToSlash(n.Place), filepath.ToSlash(f.root)), "/")
	place = strings.TrimPrefix(place, "memory/")
	if place == "" {
		place = map[string]string{"Person": "people", "Commitment": "commitments", "Profile": "me", "Preference": "me"}[n.Type]
	}
	if place == "" && n.Type == "Topic" && n.Title != "" {
		return "topics/" + slug(n.Title) + "/topic.md", false, nil
	}
	if place == "" {
		return "", false, errors.New("say where the note belongs: me, people, commitments or topics/<topic>")
	}
	parts := strings.Split(place, "/")
	for i, part := range parts {
		if parts[i] = slug(part); strings.HasPrefix(part, ".") {
			return "", false, fmt.Errorf("%s is no place in the memory", n.Place)
		}
	}
	place = strings.Join(parts, "/")
	if n.Type == "" {
		n.Type = map[string]string{"me": "Profile", "people": "Person", "commitments": "Commitment"}[place]
	}
	switch {
	case n.Type == "Preference":
		// All rules of a place are in one note, which is always read there.
		text := strings.TrimSpace(n.Body)
		if text == "" && strings.TrimSpace(n.Add) == "" {
			text = strings.TrimSpace(n.Description) // The rule may be given only there.
		}
		if n.Title != "" && text != "" && !strings.HasPrefix(text, "#") {
			text = "## " + n.Title + "\n\n" + text
		}
		n.Add, n.Body, n.Title, n.Description = strings.TrimSpace(cmp.Or(text, n.Title)+"\n\n"+n.Add), "", "", ""
		return place + "/preferences.md", false, nil
	case n.Title == "":
		return "", false, errors.New("a new note needs a title")
	case n.Type == "Duty" && path.Base(place) != "duties":
		place += "/duties"
	}
	base := place + "/" + slug(n.Title)
	if n.Type == "Commitment" && place == "commitments" {
		base = place + "/" + startDay(*n, clock.Now().Format(time.DateOnly)) + "-" + slug(n.Title)
	}
	for count := 1; ; count++ {
		if name = base + ".md"; count > 1 {
			name = fmt.Sprintf("%s-%d.md", base, count)
		}
		if reserved(name) {
			continue
		}
		if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			return name, true, nil
		} else if err != nil {
			return "", false, err
		}
	}
}

// apply takes over what a new version of a note says and reports whether it changes
// anything.
func (n *Note) apply(next Note, source Source, create bool) (bool, error) {
	if n.Broken {
		// The text that could not be read stays, below front matter that can be.
		n.Broken, n.head, n.front, n.Title = false, "", nil, ""
	}
	if create {
		next.Type = cmp.Or(next.Type, typeOf(n.Path))
		if next.Type == "Commitment" {
			next.State = cmp.Or(next.State, "active")
		}
		if fixed, ok := always[n.Path]; ok {
			next.Description = cmp.Or(next.Description, fixed.Description)
		} else if path.Base(n.Path) == "preferences.md" {
			next.Description = cmp.Or(next.Description, "What to do and what not to do in "+path.Base(path.Dir(n.Path))+".")
			next.Title = "Preferences in " + path.Base(path.Dir(n.Path))
		}
		n.Title = ""
	} else if n.value(keyType) == nil {
		next.Type = cmp.Or(next.Type, typeOf(n.Path))
	}
	before := n.head + "\x00" + n.Body
	oldTitle, oldText, oldDescription := n.Title, n.Text(), n.Description

	body := n.Body
	if next.Body != "" {
		body = next.Body
	}
	if add := strings.TrimSpace(next.Add); add != "" && !hasParagraph(body, add) {
		body = strings.TrimRight(body, "\r\n\t ") + "\n\n" + add + "\n"
	}
	title := cmp.Or(next.Title, oldTitle, nameOf(n.Path))
	if body != n.Body || create || title != oldTitle {
		first, rest, _ := strings.Cut(strings.TrimLeft(body, "\r\n"), "\n")
		switch heading, found := strings.CutPrefix(first, "# "); {
		case !found:
			body = "# " + title + "\n\n" + strings.TrimLeft(body, "\r\n")
		case strings.TrimSpace(heading) == oldTitle && title != oldTitle:
			body = "# " + title + "\n" + rest
		}
		n.Body = "\n" + strings.TrimSpace(body) + "\n"
	}

	next.Title = title
	if next.Description == "" && (oldDescription == "" || oldDescription == summary(oldText)) {
		next.Description = summary(n.Text())
	}
	current := n.fields()
	for _, key := range []string{keyType, keyTitle, keyDescription, keyState, keyStarts, keyEnds, keyKind} {
		if value := *next.fields()[key]; value != "" && (value != *current[key] || n.value(key) == nil) {
			if err := n.Set(key, strings.TrimSpace(value)); err != nil {
				return false, err
			}
		}
	}
	if next.front != nil {
		for i := 0; i+1 < len(next.front.Content); i += 2 {
			key := next.front.Content[i].Value
			if known(key) || same(n.value(key), next.front.Content[i+1]) {
				continue
			}
			if err := n.Set(key, next.front.Content[i+1]); err != nil {
				return false, err
			}
		}
	}
	if before == n.head+"\x00"+n.Body {
		return false, nil
	}
	return true, n.stamp(source, create)
}

// hasParagraph reports whether a text is there already, and not only as a part of a
// longer paragraph that says something else.
func hasParagraph(body, text string) bool {
	return strings.Contains("\n\n"+strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))+"\n\n", "\n\n"+text+"\n\n")
}

// stamp records who wrote a note, when, and where it was heard.
func (n *Note) stamp(source Source, create bool) error {
	now := clock.Now()
	if create {
		if err := n.Set(keyCreated, now.Format(time.DateOnly)); err != nil {
			return err
		}
	}
	type generated struct {
		By string `yaml:"by"`
		At string `yaml:"at"`
	}
	if err := n.Set(keyGenerated, generated{source.By, now.UTC().Format(time.RFC3339)}); err != nil {
		return err
	}
	if source.Resource == "" {
		return nil
	}
	var sources []map[string]any
	if old := n.value(keySources); old != nil && old.Decode(&sources) != nil {
		return nil // Somebody has written them in another way, and that stays.
	}
	if slices.ContainsFunc(sources, func(s map[string]any) bool { return s["resource"] == source.Resource }) {
		return nil
	}
	entry := map[string]any{"resource": source.Resource}
	if source.Title != "" {
		entry["title"] = source.Title
	}
	return n.Set(keySources, append(sources, entry))
}

func typeOf(name string) string {
	if path.Base(name) == "preferences.md" {
		return "Preference"
	}
	if path.Base(name) == "topic.md" {
		return "Topic"
	}
	if path.Base(path.Dir(name)) == "duties" {
		return "Duty"
	}
	return cmp.Or(map[string]string{"me": "Profile", "people": "Person", "commitments": "Commitment"}[path.Dir(name)], "Note")
}

// edit changes one file. It starts over from the new text if somebody else, who does
// not know of the lock, has changed the file in between.
func (f *Folder) edit(ctx context.Context, root *os.Root, name string, change func(note *Note, exists bool) (bool, error)) (bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		note, err := readNote(root, name)
		exists := !errors.Is(err, fs.ErrNotExist)
		if err != nil && exists {
			return false, err
		} else if !exists {
			note = Note{Path: name}
		}
		revision := note.Revision
		changed, err := change(&note, exists)
		if err != nil || !changed {
			return false, err
		}
		if err := replaceFile(root, name, note.Bytes(), func() error {
			if f.beforeRename != nil {
				f.beforeRename()
			}
			now, err := readNote(root, name)
			if exists && err == nil && now.Revision == revision || !exists && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return errRaced
		}); !errors.Is(err, errRaced) {
			return err == nil, err
		}
	}
}

// Move gives a note another path and corrects the links to it and in it.
func (f *Folder) Move(ctx context.Context, name, newPath string) error {
	name, err := f.clean(name)
	if err != nil {
		return err
	}
	if newPath, err = f.clean(newPath); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.with(func(root *os.Root) error {
		if name == newPath {
			return nil
		}
		if _, err := root.Lstat(name); err != nil {
			return err
		}
		if _, err := root.Lstat(newPath); err == nil {
			return fmt.Errorf("there is a note at %s already; add to it, then forget the other one", newPath)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := makeFolder(root, path.Dir(newPath)); err != nil {
			return err
		}
		if err := root.Rename(name, newPath); err != nil {
			return err
		}
		if err := errors.Join(syncFolder(root, path.Dir(name)), syncFolder(root, path.Dir(newPath))); err != nil {
			return err
		}
		notes, err := f.scan(root)
		for _, each := range notes {
			_, changeErr := f.edit(ctx, root, each.Path, func(note *Note, exists bool) (bool, error) {
				was := each.Path
				if was == newPath {
					was = name
				}
				text := relink(note.Body, was, each.Path, name, newPath)
				changed := exists && text != note.Body
				note.Body = text
				return changed, nil
			})
			err = errors.Join(err, changeErr)
		}
		err = errors.Join(err, f.changeLog(root, func(text string) string { return relink(text, logFile, logFile, name, newPath) }))
		if note, readErr := readNote(root, newPath); readErr == nil {
			f.record(root, "Moved "+noteLink(note))
		}
		err = errors.Join(err, f.changeState(func(s *state) {
			for i := range s.Raised {
				for _, side := range []*string{&s.Raised[i].A, &s.Raised[i].B} {
					if *side == name {
						*side = newPath
					}
				}
			}
		}))
		_, scanErr := f.scan(root)
		slog.Info("memory.moved", "from", name, "to", newPath)
		return errors.Join(err, scanErr)
	})
}

// Forgotten is what was removed, and where.
type Forgotten struct {
	Paths []string
	Texts []string
}

// Forget removes a note, or with phrases every sentence that holds one of them: in the
// note at the path, or in all notes if there is no path. A note goes as a whole if its
// title holds a phrase or nothing else is left of it.
func (f *Folder) Forget(ctx context.Context, name string, phrases []string) (gone Forgotten, err error) {
	if name != "" {
		if name, err = f.clean(name); err != nil {
			return gone, err
		}
	}
	phrase := phrasesPattern(phrases)
	if name == "" && phrase == nil {
		return gone, errors.New("say which note or which phrases to forget")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	err = f.with(func(root *os.Root) error {
		if name != "" {
			if _, err := root.Lstat(name); err != nil {
				return err
			}
		}
		notes, err := f.scan(root)
		var deleted []string
		for _, each := range notes {
			if name != "" && each.Path != name {
				continue
			}
			whole := phrase == nil || phrase.MatchString(each.Title)
			var texts []string
			changed, editErr := f.edit(ctx, root, each.Path, func(note *Note, exists bool) (bool, error) {
				texts = nil
				if !exists || whole {
					return false, nil
				}
				var body string
				if body, texts = cut(note.Body, phrase); note.Broken || len(texts) == 0 && !phrase.MatchString(note.Description) {
					note.Body, note.head = body, ""
					return len(texts) > 0, nil
				}
				note.Body = strings.TrimRight(body, "\r\n") + "\n"
				whole = note.Text() == "" && !fixed(note.Path)
				if phrase.MatchString(note.Description) {
					if err := note.Set(keyDescription, orNil(summary(note.Text()))); err != nil {
						return false, err
					}
				}
				return !whole, nil
			})
			err = errors.Join(err, editErr)
			if whole && editErr == nil {
				if keep, ok := always[each.Path]; ok {
					editErr = writeFile(root, each.Path, blank(keep))
				} else if editErr = root.Remove(each.Path); editErr == nil {
					editErr = syncFolder(root, path.Dir(each.Path))
					deleted = append(deleted, each.Path)
				}
				err = errors.Join(err, editErr)
				texts, changed = []string{each.Text()}, editErr == nil
			}
			if changed {
				gone.Paths, gone.Texts = append(gone.Paths, each.Path), append(gone.Texts, texts...)
			}
		}
		for _, lost := range deleted {
			for _, each := range notes {
				if slices.Contains(deleted, each.Path) {
					continue
				}
				_, editErr := f.edit(ctx, root, each.Path, func(note *Note, exists bool) (bool, error) {
					text := unlink(note.Body, note.Path, lost)
					changed := exists && text != note.Body
					note.Body = text
					return changed, nil
				})
				err = errors.Join(err, editErr)
			}
		}
		if len(gone.Paths) == 0 {
			return err
		}
		// The log names notes by their title, which can be what has to be forgotten.
		err = errors.Join(err, f.changeLog(root, func(text string) string {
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
		}))
		err = errors.Join(err, f.changeState(func(s *state) {
			s.Raised = slices.DeleteFunc(s.Raised, func(each raised) bool {
				return slices.Contains(deleted, each.A) || slices.Contains(deleted, each.B)
			})
		}))
		f.record(root, "Forgot something that the owner no longer wants kept")
		_, scanErr := f.scan(root)
		slog.Info("memory.forgotten", "notes", len(gone.Paths))
		return errors.Join(err, scanErr)
	})
	return gone, err
}

func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// fixed notes stay when they are empty, because other parts look for them.
func fixed(name string) bool { _, ok := always[name]; return ok || path.Base(name) == "topic.md" }

// reserved files belong to the format or to the programs that read the folder. The
// Mac's file system does not tell upper from lower case.
func reserved(name string) bool {
	return slices.Contains([]string{indexFile, logFile, "agents.md", "claude.md"}, strings.ToLower(path.Base(name)))
}

// clean makes a path from the folder of what a model or a person writes.
func (f *Folder) clean(name string) (string, error) {
	text := filepath.ToSlash(strings.TrimSpace(name))
	if rest, ok := strings.CutPrefix(text, filepath.ToSlash(f.root)+"/"); ok {
		text = rest
	}
	text = path.Clean(strings.TrimPrefix(text, "memory/"))
	if !strings.HasSuffix(text, ".md") {
		text += ".md"
	}
	if !filepath.IsLocal(filepath.FromSlash(text)) || strings.ContainsAny(text, "\x00\n\r\\") {
		return "", fmt.Errorf("%q is not a path in the memory folder, such as people/anna.md", name)
	}
	for part := range strings.SplitSeq(text, "/") {
		if strings.HasPrefix(part, ".") {
			return "", fmt.Errorf("%q is hidden; notes are not", name)
		}
	}
	if reserved(text) {
		return "", fmt.Errorf("%s is not a note", text)
	}
	return text, nil
}

func readNote(root *os.Root, name string) (Note, error) {
	data, err := readFile(root, name)
	if err != nil {
		return Note{}, err
	}
	return ParseNote(name, data), nil
}

func readFile(root *os.Root, name string) ([]byte, error) {
	// O_NONBLOCK: a pipe would otherwise hold up the Host for ever.
	file, err := root.OpenFile(filepath.FromSlash(name), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	if info.Size() > maxNote && name != logFile {
		return nil, fmt.Errorf("%s has %d bytes, which is too long for a note", name, info.Size())
	}
	return io.ReadAll(file)
}

func writeFile(root *os.Root, name string, data []byte) error {
	return replaceFile(root, name, data, func() error { return nil })
}

// replaceFile writes a whole file at once and for good. The check runs right before.
func replaceFile(root *os.Root, name string, data []byte, check func() error) error {
	folder := path.Dir(name)
	if err := makeFolder(root, folder); err != nil {
		return err
	}
	temporary := path.Join(folder, ".write-"+rand.Text())
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err == nil {
		err = check()
	}
	if err == nil {
		err = root.Rename(temporary, name)
	}
	if err != nil {
		_ = root.Remove(temporary)
		return err
	}
	return syncFolder(root, folder)
}

func makeFolder(root *os.Root, folder string) error {
	if _, err := root.Stat(folder); err == nil {
		return nil
	}
	if err := root.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	for ; folder != "."; folder = path.Dir(folder) {
		if err := syncFolder(root, path.Dir(folder)); err != nil {
			return err
		}
	}
	return nil
}

func syncFolder(root *os.Root, folder string) error {
	file, err := root.Open(folder)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
