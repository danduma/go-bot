package memory

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"kami/harness/clock"
)

// UpkeepID marks the message that starts an upkeep run.
const UpkeepID = "memory-upkeep"

// KnowNotes takes the notes that a new account starts with as they are, so that the
// first upkeep waits for something to put in order. Later calls change nothing.
func (f *Folder) KnowNotes() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.with(func(root *os.Root) error {
		_, err := f.scan(root)
		return errors.Join(err, f.changeState(func(s *state) {
			if s.Upkept == nil {
				s.Upkept = f.revisions()
			}
		}))
	})
}

// DueUpkeep closes the commitments that are over and lists the notes that are new,
// different or gone since the last upkeep. Without any there is nothing to put in order.
func (f *Folder) DueUpkeep(ctx context.Context) (changed []string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	err = f.with(func(root *os.Root) error {
		if err := f.closePast(ctx, root); err != nil {
			return err
		}
		notes, scanErr := f.scan(root)
		s, err := f.loadState()
		if err != nil {
			return errors.Join(scanErr, err)
		}
		changed = f.pending(notes, s)
		if scanErr != nil && len(notes) > 0 { // One file that cannot be read does not stop the others.
			slog.Warn("read the memory", "error", scanErr)
			return nil
		}
		return scanErr
	})
	return changed, err
}

// pending are the notes that no upkeep has seen as they are now, or not that they are gone.
func (f *Folder) pending(notes []Note, s state) []string {
	var out []string
	for _, n := range notes {
		// An empty note, such as that of a new topic, has nothing to put in order.
		if s.Upkept[n.Path] != n.Revision && (n.Text() != "" || n.Description != "") {
			out = append(out, n.Path)
		}
	}
	now := f.revisions()
	for _, name := range slices.Sorted(maps.Keys(s.Upkept)) {
		if _, there := now[name]; !there {
			out = append(out, name)
		}
	}
	return out
}

// closePast marks what has ended as done. An idea and what the owner still waits for
// stay as they are.
func (f *Folder) closePast(ctx context.Context, root *os.Root) error {
	notes, err := f.scan(root)
	if len(notes) == 0 {
		return err
	}
	zone, now := f.zoneOf(Source{}), clock.Now()
	over := func(n Note) bool {
		if !n.binding() || n.State != "" && n.State != "active" {
			return false
		}
		_, to, err := n.span(zone)
		return err == nil && !to.IsZero() && !to.After(now)
	}
	var problems error
	for _, each := range notes {
		if !over(each) {
			continue
		}
		changed, err := f.edit(ctx, root, each.Path, func(n *Note, exists bool) (bool, error) {
			if !exists || !over(*n) {
				return false, nil
			}
			return true, errors.Join(n.Set(keyState, "done"), n.stamp(Source{By: "kami"}, false))
		})
		problems = errors.Join(problems, err)
		if changed {
			f.record(root, "Done: "+noteLink(each))
			slog.Info("memory.saved", "path", each.Path)
		}
	}
	return problems
}

// StartUpkeep remembers the notes as they are now. told are the changed ones that this
// upkeep was told of. What others have changed since then, or change from here on, is
// left for the next upkeep.
func (f *Folder) StartUpkeep(told []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.with(func(root *os.Root) error {
		notes, err := f.scan(root)
		if len(notes) == 0 && err != nil {
			return err
		}
		s, err := f.loadState()
		if err != nil {
			return err
		}
		f.run = f.revisions()
		for _, name := range f.pending(notes, s) {
			if slices.Contains(told, name) {
				continue
			}
			delete(f.run, name)
			if old, known := s.Upkept[name]; known {
				f.run[name] = old
			}
		}
		return nil
	})
}

// FinishUpkeep saves that the notes are in order, as they were at the start and as the
// upkeep itself has changed them.
func (f *Folder) FinishUpkeep() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.run == nil {
		return errors.New("no upkeep was started")
	}
	run := f.run
	f.run = nil
	return f.changeState(func(s *state) { s.Upkept = run })
}

func (f *Folder) revisions() map[string]string {
	out := make(map[string]string, len(f.cache))
	for name, each := range f.cache {
		out[name] = each.note.Revision
	}
	return out
}

// follow is called before the upkeep changes notes. Its result is called after that and
// a scan, and takes these changes as known. A note that others have changed as well stays
// for the next upkeep, and so does the note to that takes something over from such a
// note from. Both are empty if nothing is taken over. The lock is held.
func (f *Folder) follow(root *os.Root, source Source, from, to string) (func(), error) {
	if !source.Upkeep || f.run == nil {
		return func() {}, nil
	}
	if notes, err := f.scan(root); len(notes) == 0 && err != nil {
		return nil, err
	}
	before := f.revisions()
	unseen := from != "" && f.run[from] != before[from]
	return func() {
		now := f.revisions()
		for name, revision := range now {
			if unseen && name == to {
				continue
			}
			if before[name] != revision && f.run[name] == before[name] {
				f.run[name] = revision
			}
		}
		for name := range before {
			if _, there := now[name]; !there {
				delete(f.run, name)
			}
		}
	}, nil
}

// pieces are what a note says, each as its bare words: the sentences of its text, and
// what its front matter says in words. A description that was made of the text says
// nothing more, and joins the lines of a list to one sentence.
func (n Note) pieces() []string {
	parts := []string{n.Starts, n.Ends}
	if n.Description != summary(n.Text()) {
		parts = append(parts, sentencesOf(n.Description)...)
	}
	if n.Title != nameOf(n.Path) {
		parts = append(parts, n.Title)
	}
	parts = append(parts, sentencesOf(n.Text())...)
	var out []string
	for _, part := range parts {
		if part = wordsOf(n.Path, part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// lost are the pieces that another version of a note, or another note, does not have.
func (n Note) lost(next Note) []string { return absent(n.pieces(), next) }

func absent(pieces []string, from Note) []string {
	there := " " + strings.Join(from.pieces(), " ") + " "
	return slices.DeleteFunc(pieces, func(piece string) bool { return strings.Contains(there, " "+piece+" ") })
}

// addsTo reports whether a note says something that is no whole sentence of another one.
// Inside a longer sentence the same words can mean the opposite.
func (n Note) addsTo(other Note) bool {
	there := other.pieces()
	return slices.ContainsFunc(n.pieces(), func(piece string) bool { return !slices.Contains(there, piece) })
}

func sentencesOf(text string) []string {
	var out []string
	block := ""
	end := func() {
		from := 0
		for _, at := range sentence.FindAllStringIndex(block, -1) {
			out = append(out, block[from:at[1]])
			from = at[1]
		}
		out, block = append(out, block[from:]), ""
	}
	alone := false
	for line := range strings.SplitSeq(text, "\n") {
		if alone || strings.TrimSpace(line) == "" || listed.MatchString(line) || earlier.MatchString(line) || strings.HasPrefix(line, "|") {
			end()
		}
		block += line + " " // A sentence may be wrapped over lines.
		alone = strings.HasPrefix(line, "#")
	}
	end()
	return out
}

// wordsOf leaves out marks around words, and where a link to another note leads, which
// changes when that note is moved.
func wordsOf(file, text string) string {
	text = replaceMatches(linked, text, func(groups []string) string {
		if _, _, ok := target(file, groups[2]); groups[2] != "" && ok {
			return groups[1]
		}
		return groups[0]
	})
	var words []string
	for _, word := range strings.Fields(text) {
		if word = strings.Trim(word, "#*_`>|\"'“”‘’()[].,;:!?…。！？、，"); word != "" && word != "-" && word != "+" {
			words = append(words, strings.ToLower(word))
		}
	}
	return strings.Join(words, " ")
}

func hashOf(piece string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(piece)))[:16] }

// in finds the phrase in the words of a note.
func (p phrase) in(words []string) (string, bool) {
	for i := 0; i+p.Words <= len(words); i++ {
		if text := strings.Join(words[i:i+p.Words], " "); hashOf(text) == p.Hash {
			return text, true
		}
	}
	return "", false
}

// others are the pieces of a note that the upkeep did not write, also those that are now
// inside a sentence of its own.
func (w written) others(n Note) []string {
	pieces := n.pieces()
	out := slices.DeleteFunc(slices.Clone(pieces), func(piece string) bool { return slices.Contains(w.Own, hashOf(piece)) })
	words := strings.Fields(strings.Join(pieces, " "))
	for _, kept := range w.Kept {
		if text, there := kept.in(words); there && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

// keepFacts stops an upkeep that would drop what a note says. What it wrote into a
// topic's summary itself comes from other notes, so that may be written anew.
func (f *Folder) keepFacts(before, after Note) error {
	s, err := f.loadState()
	if err != nil {
		return err
	}
	lost := absent(s.Summaries[before.Path].others(before), after)
	if len(lost) == 0 {
		return nil
	}
	return fmt.Errorf("nothing was saved, because %s would lose this: %q. Keep it word for word, after \"Earlier:\" if it is no longer true, or first take it to another note with move and text", before.Path, lost)
}

// summarized remembers which sentences of a topic's summary the upkeep wrote, and what
// others had written that is now a part of them.
func (f *Folder) summarized(before, after Note) error {
	if path.Base(after.Path) != "topic.md" {
		return nil
	}
	added, pieces := after.lost(before), after.pieces()
	return f.changeState(func(s *state) {
		old := s.Summaries[after.Path]
		var next written
		for _, piece := range pieces {
			if hash := hashOf(piece); slices.Contains(added, piece) || slices.Contains(old.Own, hash) {
				next.Own = append(next.Own, hash)
			}
		}
		for _, piece := range old.others(before) {
			if hash := hashOf(piece); !slices.Contains(pieces, piece) || slices.Contains(next.Own, hash) {
				next.Kept = append(next.Kept, phrase{hash, len(strings.Fields(piece))})
			}
		}
		if s.Summaries == nil {
			s.Summaries = map[string]written{}
		}
		s.Summaries[after.Path] = next
	})
}

// moveText takes a part of a note to another one, which is made if it is not there. It
// brings its sources with it. The part is in both notes for a moment, and never in none.
func (f *Folder) moveText(ctx context.Context, root *os.Root, source Source, name, to, text string) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	missing := fmt.Errorf("%s does not have this text word for word; read it again", name)
	from, err := readNote(root, name)
	if err != nil {
		return err
	}
	if from.Broken {
		return unreadable(name)
	}
	if err := distinct(root, name, to); err != nil {
		return err
	}
	if !strings.Contains(from.Text(), text) {
		return missing
	}
	_, err = f.edit(ctx, root, to, func(note *Note, exists bool) (bool, error) {
		if note.Broken {
			return false, unreadable(to)
		}
		next := Note{Add: relink(text, name, to, "", "")}
		if !exists {
			next.Title = nameOf(to)
		}
		changed, err := note.apply(next, source, !exists)
		if err != nil {
			return false, err
		}
		more, err := note.takeSources(from)
		return changed || more, err
	})
	if err != nil {
		return err
	}
	_, err = f.edit(ctx, root, name, func(note *Note, exists bool) (bool, error) {
		left, right, found := strings.Cut(note.Text(), text)
		if !exists || note.Broken || !found {
			return false, missing
		}
		breaks := max(len(left)-len(strings.TrimRight(left, "\n")), len(right)-len(strings.TrimLeft(right, "\n")))
		rest := strings.TrimRight(left, "\n") + strings.Repeat("\n", min(breaks, 2)) + strings.TrimLeft(right, "\n")
		copied := note.Description == summary(note.Text())
		changed, err := note.apply(Note{Body: "# " + note.Title + "\n\n" + strings.TrimSpace(rest)}, source, false)
		if err == nil && copied && note.Text() == "" {
			// Kami made the description of the text that is gone. Left here, it would pass for the owner's own.
			err = note.Set(keyDescription, nil)
		}
		return changed, err
	})
	if err != nil {
		return err
	}
	if note, err := readNote(root, to); err == nil {
		f.record(root, "Moved a part of "+noteLink(from)+" to "+noteLink(note))
	}
	slog.Info("memory.moved", "from", name, "to", to, "part", true)
	return nil
}

func unreadable(name string) error {
	return fmt.Errorf("the front matter of %s cannot be read; save the note to repair it first", name)
}

// distinct tells two notes from two spellings of one file, which the Mac allows.
func distinct(root *os.Root, name, other string) error {
	first, err := root.Stat(name)
	if err != nil {
		return err
	}
	second, err := root.Stat(other)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if os.SameFile(first, second) {
		return fmt.Errorf("%s and %s are the same note", name, other)
	}
	return nil
}

// Merge puts everything that one note says into another one about the same thing, with
// its sources, and then removes it. Links to it lead to the other note.
func (f *Folder) Merge(ctx context.Context, source Source, name, into string) error {
	name, err := f.clean(name)
	if err != nil {
		return err
	}
	if into, err = f.clean(into); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.with(func(root *os.Root) error {
		from, err := readNote(root, name)
		if err != nil {
			return err
		}
		switch {
		case from.Broken:
			return unreadable(name)
		case fixed(name):
			return fmt.Errorf("%s is always there; move parts of it with text", name)
		case from.Type == "Duty":
			return fmt.Errorf("%s is a duty; stop it with remove_duty", name)
		}
		if err := distinct(root, name, into); err != nil {
			return err
		}
		done, err := f.follow(root, source, name, into)
		if err != nil {
			return err
		}
		if _, err := f.edit(ctx, root, into, func(note *Note, exists bool) (bool, error) {
			switch {
			case !exists:
				return false, fmt.Errorf("there is no note at %s; use move", into)
			case note.Broken:
				return false, unreadable(into)
			}
			return note.absorb(from, source)
		}); err != nil {
			return err
		}
		if now, err := readNote(root, name); err != nil {
			return err
		} else if now.Revision != from.Revision {
			return fmt.Errorf("%s was changed at this moment; merge again: %w", name, ErrChanged)
		}
		if err := errors.Join(root.Remove(name), syncFolder(root, path.Dir(name))); err != nil {
			return err
		}
		err = f.redirect(ctx, root, name, into, false)
		if note, readErr := readNote(root, into); readErr == nil {
			f.record(root, "Merged "+oneLine(from.Title)+" into "+noteLink(note))
		}
		_, scanErr := f.scan(root)
		done()
		slog.Info("memory.merged", "from", name, "to", into)
		return errors.Join(err, scanErr)
	})
}

// absorb adds what another note says and this one does not.
func (n *Note) absorb(from Note, source Source) (bool, error) {
	var details []string
	tell := func(key, value string) { details = append(details, key+": "+value) }
	// What still holds would no longer clash with anything inside an idea or what is over.
	reopened := from.binding() && isCommitment(*n) && slices.Contains([]string{"idea", "done", "dropped"}, n.State)
	if reopened || isCommitment(from) && !isCommitment(*n) {
		if reopened || cmp.Or(n.Type, typeOf(n.Path)) == "Note" {
			// It is the commitment from now on, so its dates and state hold, not those of the note.
			for _, each := range [][3]string{{"State", n.State, from.State}, {"Kind", n.Kind, from.Kind}, {"Dates", n.dates(), from.dates()}} {
				if each[1] != "" && each[1] != each[2] {
					tell(each[0]+" of "+n.Title, each[1])
				}
			}
			for _, key := range []string{keyState, keyKind, keyStarts, keyEnds} {
				if err := n.Set(key, nil); err != nil {
					return false, err
				}
			}
			if err := n.Set(keyType, "Commitment"); err != nil {
				return false, err
			}
		} else if from.binding() {
			return false, fmt.Errorf("%s is a commitment that still holds and %s is a %s; keep both, with a link between them", from.Path, n.Path, cmp.Or(n.Type, typeOf(n.Path)))
		}
	}
	from.Body = relink(from.Body, from.Path, n.Path, from.Path, n.Path)
	from.Path = n.Path // Its links are now those of this note.
	next := Note{}
	if n.Starts == "" && n.Ends == "" {
		next.Starts, next.Ends = from.Starts, from.Ends
	}
	if n.Kind == "" {
		next.Kind = from.Kind
	}
	if n.State == "" {
		next.State = from.State
	}
	for _, each := range [][3]string{{"State", from.State, n.State + next.State}, {"Kind", from.Kind, n.Kind + next.Kind},
		{"Dates", from.dates(), Note{Starts: n.Starts + next.Starts, Ends: n.Ends + next.Ends}.dates()}} {
		if each[1] != "" && each[1] != each[2] {
			tell(each[0], each[1])
		}
	}
	var extra []func() error
	if from.front != nil {
		for i := 0; i+1 < len(from.front.Content); i += 2 {
			key, value := from.front.Content[i].Value, from.front.Content[i+1]
			switch mine := n.value(key); {
			case known(key) || same(mine, value):
			case mine == nil:
				extra = append(extra, func() error { return n.Set(key, value) })
			default:
				text, err := inline(value)
				if err != nil {
					return false, err
				}
				tell(key, text)
			}
		}
	}
	if created := from.Key(keyCreated); created != "" && (n.Key(keyCreated) == "" || created < n.Key(keyCreated)) {
		extra = append(extra, func() error { return n.Set(keyCreated, created) })
	}

	describes := from.Description != "" && from.Description != summary(from.Text()) && Note{Description: from.Description}.addsTo(*n)
	section := details
	if describes {
		section = append([]string{from.Description}, section...)
	}
	if (Note{Path: n.Path, Title: nameOf(n.Path), Body: "# -\n" + from.Text()}).addsTo(*n) {
		section = append(section, from.Text())
	}
	if len(section) > 0 || (Note{Title: from.Title}).addsTo(*n) {
		// The heading says what the text is about, which its sentences may not.
		next.Add = strings.Join(append([]string{"## " + from.Title}, section...), "\n\n")
	}
	changed, err := n.apply(next, source, false)
	if err != nil {
		return false, err
	}
	for _, set := range extra {
		if err := set(); err != nil {
			return false, err
		}
	}
	more, err := n.takeSources(from)
	if err != nil || changed || !more && len(extra) == 0 {
		return changed, err
	}
	return true, n.stamp(source, false)
}
