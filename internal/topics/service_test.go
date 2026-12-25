package topics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/localstate"
)

// journalChats exercises the boundary with real Session v4 files. Titles are
// separate metadata, just as they are in the Host; existing journals stay intact.
type journalChats struct{ store sessionformat.FileStore }

func (j *journalChats) EnsureTopicChat(ctx context.Context, id, title, slug string) error {
	if _, err := j.store.ReadHeader(ctx, id); errors.Is(err, os.ErrNotExist) {
		journal, err := j.store.Create(ctx, sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: id, CreatedAt: clock.Now().UnixMilli(), CWD: j.store.ProjectCWD})
		if err != nil {
			return err
		}
		if err := journal.Close(); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	name, err := j.store.Path(id)
	if err != nil {
		return err
	}
	data, err := json.Marshal(map[string]string{"title": title, "topic": slug})
	if err != nil {
		return err
	}
	return localstate.WritePrivate(filepath.Join(filepath.Dir(name), "topic.json"), data)
}
func (j *journalChats) title(t *testing.T, id string) string {
	t.Helper()
	name, err := j.store.Path(id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(name), "topic.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]string
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	return fields["title"]
}
func fixture(t *testing.T) (*Service, *journalChats) {
	t.Helper()
	root := t.TempDir()
	claims := &sessionformat.ProcessClaims{}
	chats := &journalChats{sessionformat.FileStore{Root: filepath.Join(root, "sessions"), ProjectCWD: root, Claim: claims.Acquire}}
	return New(memory.NewFolder(filepath.Join(root, "memory")), filepath.Join(root, "state", "topics.json"), chats), chats
}
func mustCreate(t *testing.T, s *Service, title string) Topic {
	t.Helper()
	topic, err := s.Create(context.Background(), title)
	if err != nil {
		t.Fatal(err)
	}
	return topic
}
func reopen(s *Service, j *journalChats) *Service {
	return New(memory.NewFolder(s.folder.Root()), s.statePath, j)
}

func TestCreateRenameArchive(t *testing.T) {
	s, chats := fixture(t)
	ctx := context.Background()
	topic := mustCreate(t, s, "Travel")
	if topic.Slug != "travel" || topic.Path != "topics/travel/topic.md" || uuid.Validate(topic.SessionID) != nil {
		t.Fatalf("topic = %+v", topic)
	}
	if chats.title(t, topic.SessionID) != "Travel" {
		t.Fatal("topic chat lacks its fixed title")
	}
	note, err := s.folder.Read(topic.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(note.Bytes()), "\nx-session: "+topic.SessionID+"\n") {
		t.Fatalf("topic note does not name its chat: %s", note.Bytes())
	}
	renamed, err := s.Rename(ctx, topic.Slug, "Journeys")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Slug != topic.Slug || renamed.SessionID != topic.SessionID || chats.title(t, topic.SessionID) != "Journeys" {
		t.Fatalf("rename = %+v", renamed)
	}
	if _, err := s.Archive(ctx, topic.Slug, true); err != nil {
		t.Fatal(err)
	}
	visible, err := s.List(false)
	if err != nil || len(visible) != 0 {
		t.Fatalf("visible = %+v, %v", visible, err)
	}
	all, err := s.List(true)
	if err != nil || len(all) != 1 || !all[0].Archived {
		t.Fatalf("all = %+v, %v", all, err)
	}
	if _, err := s.Archive(ctx, topic.Slug, false); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ChatVisible(topic.SessionID); err != nil || !ok {
		t.Fatalf("restored = %v, %v", ok, err)
	}
}
func TestDuplicateTitlesKeepDistinctNotesAndChats(t *testing.T) {
	s, _ := fixture(t)
	a := mustCreate(t, s, "Travel")
	b := mustCreate(t, s, "Travel")
	if a.Slug == b.Slug || a.SessionID == b.SessionID {
		t.Fatalf("duplicates overwrite: %+v %+v", a, b)
	}
	for _, topic := range []Topic{a, b} {
		if _, err := s.folder.Read(topic.Path); err != nil {
			t.Fatal(err)
		}
	}
}
func TestFromChatPreservesJournal(t *testing.T) {
	s, chats := fixture(t)
	ctx := context.Background()
	id := uuid.NewString()
	if err := chats.EnsureTopicChat(ctx, id, "Old side chat", ""); err != nil {
		t.Fatal(err)
	}
	journal, _, err := chats.store.Open(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	message := sessionformat.Event{Type: "user/message", Seq: 0, Time: clock.Now().UnixMilli(), SurfaceOp: json.RawMessage(`"append"`), Data: json.RawMessage(`{"id":"original","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"Keep my night train plans"}]}`)}
	if err := journal.Append(ctx, []sessionformat.Event{message}); err != nil {
		_ = journal.Close()
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	name, _ := chats.store.Path(id)
	before, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	topic, err := s.FromChat(ctx, "Night trains", id)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) || topic.SessionID != id {
		t.Fatal("conversion replaced the original journal")
	}
	if got, err := s.ChatTopic(id); err != nil || got != topic.Slug {
		t.Fatalf("binding = %q, %v", got, err)
	}
	if _, err := s.FromChat(ctx, "Again", id); err == nil {
		t.Fatal("same chat became two topics")
	}
}
func TestRecoverAfterNoteBeforeChat(t *testing.T) {
	s, chats := fixture(t)
	ctx := context.Background()
	// A real filesystem error interrupts publication after the topic note.
	if err := os.WriteFile(chats.store.Root, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	topic, err := s.Create(ctx, "Travel")
	if err == nil {
		t.Fatal("expected filesystem failure")
	}
	if topic.SessionID == "" {
		t.Fatal("failed create must return its saved topic for recovery")
	}
	if _, err := s.folder.Read(topic.Path); err != nil {
		t.Fatal("note was not saved first", err)
	}
	if err := os.Remove(chats.store.Root); err != nil {
		t.Fatal(err)
	}
	restarted := reopen(s, chats)
	if err := restarted.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := restarted.List(true)
	if err != nil || len(list) != 1 || list[0].SessionID != topic.SessionID {
		t.Fatalf("recovery = %+v, %v", list, err)
	}
	if chats.title(t, topic.SessionID) != "Travel" {
		t.Fatal("recovery lost title")
	}
}
func TestRecoverInterruptedRenameUsesNoteTitle(t *testing.T) {
	s, chats := fixture(t)
	topic := mustCreate(t, s, "Travel")
	ctx := context.Background()
	// Persist exactly the first half of rename, without rewriting the journal.
	if _, _, err := s.folder.Save(ctx, memory.Note{Path: topic.Path, Title: "Journeys"}, memory.Source{By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := reopen(s, chats).Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if chats.title(t, topic.SessionID) != "Journeys" {
		t.Fatal("recovery did not finish rename")
	}
}
func TestSeedOnlyOnceIncludingRenamedAndArchivedFirstTopic(t *testing.T) {
	s, chats := fixture(t)
	ctx := context.Background()
	if err := s.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	first, err := s.Get("personal")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(ctx, first.Slug, "Home"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Archive(ctx, first.Slug, true); err != nil {
		t.Fatal(err)
	}
	restarted := reopen(s, chats)
	if err := restarted.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	all, err := restarted.List(true)
	if err != nil || len(all) != 4 {
		t.Fatalf("seeded = %+v, %v", all, err)
	}
	got, err := restarted.Get(first.Slug)
	if err != nil || got.Title != "Home" || !got.Archived || got.SessionID != first.SessionID {
		t.Fatalf("first = %+v, %v", got, err)
	}
	// Removing a default deliberately after initialization must not reseed it.
	if _, err := s.folder.Forget(ctx, "topics/work/topic.md", nil); err != nil {
		t.Fatal(err)
	}
	if err := reopen(s, chats).Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("work"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted default returned: %v", err)
	}
}
func TestChatMoveOutAndArchivedParentVisibility(t *testing.T) {
	s, chats := fixture(t)
	ctx := context.Background()
	topic := mustCreate(t, s, "Travel")
	id := uuid.NewString()
	if err := chats.EnsureTopicChat(ctx, id, "Side chat", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveChat(ctx, id, topic.Slug); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Archive(ctx, topic.Slug, true); err != nil {
		t.Fatal(err)
	}
	restarted := reopen(s, chats)
	for _, chat := range []string{id, topic.SessionID} {
		if ok, err := restarted.ChatVisible(chat); err != nil || ok {
			t.Fatalf("archived chat visible: %s %v %v", chat, ok, err)
		}
	}
	if _, err := s.Archive(ctx, topic.Slug, false); err != nil {
		t.Fatal(err)
	}
	if ok, err := restarted.ChatVisible(id); err != nil || !ok {
		t.Fatalf("restored chat = %v %v", ok, err)
	}
	if err := s.MoveChat(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if got, err := restarted.ChatTopic(id); err != nil || got != "" {
		t.Fatalf("side chat = %q %v", got, err)
	}
	if err := s.MoveChat(ctx, topic.SessionID, ""); err == nil {
		t.Fatal("primary topic chat moved out")
	}
}
func TestYearQuietChatStillVisible(t *testing.T) {
	s, chats := fixture(t)
	id := uuid.NewString()
	ctx := context.Background()
	topic := mustCreate(t, s, "Travel")
	journal, err := chats.store.Create(ctx, sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: id, CreatedAt: clock.Now().AddDate(-1, 0, 0).UnixMilli(), CWD: chats.store.ProjectCWD})
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveChat(ctx, id, topic.Slug); err != nil {
		t.Fatal(err)
	}
	old := clock.Now().Add(-366 * 24 * time.Hour)
	name, _ := chats.store.Path(id)
	if err := os.Chtimes(name, old, old); err != nil {
		t.Fatal(err)
	}
	if ok, err := reopen(s, chats).ChatVisible(id); err != nil || !ok {
		t.Fatalf("quiet chat hidden: %v %v", ok, err)
	}
}
func TestTagsResolveToStableSlugsAcrossRename(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	travel := mustCreate(t, s, "Travel")
	work := mustCreate(t, s, "Client Work")
	tags, err := s.ResolveTags("Ask @Travel and @Client Work. Again @Travel; me@Travel.example is email; @Traveler is another word.")
	want := []string{travel.Slug, work.Slug}
	if err != nil || !reflect.DeepEqual(tags, want) {
		t.Fatalf("tags = %v, %v", tags, err)
	}
	if _, err := s.Rename(ctx, travel.Slug, "Journeys"); err != nil {
		t.Fatal(err)
	}
	tags, err = s.ResolveTags("@Journeys and saved @travel")
	if err != nil || !reflect.DeepEqual(tags, []string{travel.Slug}) {
		t.Fatalf("renamed tags = %v, %v", tags, err)
	}
	if _, err := s.Archive(ctx, travel.Slug, true); err != nil {
		t.Fatal(err)
	}
	tags, err = s.ResolveTags("@Journeys")
	if err != nil || len(tags) != 0 {
		t.Fatalf("archived tags = %v, %v", tags, err)
	}
}

func TestTagPrefersCurrentTitleOverAnotherTopicsOldSlug(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	clients := mustCreate(t, s, "Work")
	if _, err := s.Rename(ctx, clients.Slug, "Clients"); err != nil {
		t.Fatal(err)
	}
	check := func(text, want string) {
		t.Helper()
		if tags, err := s.ResolveTags(text); err != nil || !reflect.DeepEqual(tags, []string{want}) {
			t.Fatalf("%s = %v, %v; want %s", text, tags, err, want)
		}
	}
	check("@Work", clients.Slug) // No topic has this title now, so the old tag still works.
	work := mustCreate(t, s, "Work")
	check("Ask @Work.", work.Slug)
	check("@work", work.Slug)
	check("@Clients", clients.Slug)
	check("@"+work.Slug, work.Slug)
	// Two topics called Work: the one made with that name keeps the tag.
	other := mustCreate(t, s, "Archive")
	if _, err := s.Rename(ctx, clients.Slug, "Work"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(ctx, other.Slug, "Work"); err != nil {
		t.Fatal(err)
	}
	check("@Work", clients.Slug)
}

func TestTopicChangesAreLoggedOnSuccess(t *testing.T) {
	s, chats := fixture(t)
	ctx := context.Background()
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	check := func(step string, want ...string) {
		t.Helper()
		var got []string
		for line := range strings.Lines(log.String()) {
			var event struct{ Msg, Topic, Session string }
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(event.Msg, "topic.") {
				if event.Session == "" {
					t.Fatalf("%s: no chat in %s", step, line)
				}
				got = append(got, event.Msg+" "+event.Topic)
			}
		}
		log.Reset()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: events = %q, want %q", step, got, want)
		}
	}
	topic := mustCreate(t, s, "Travel")
	check("create", "topic.created travel")
	side := uuid.NewString()
	if err := chats.EnsureTopicChat(ctx, side, "Side chat", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FromChat(ctx, "Trains", side); err != nil {
		t.Fatal(err)
	}
	check("promote", "topic.created trains")
	if _, err := s.Rename(ctx, topic.Slug, "Journeys"); err != nil {
		t.Fatal(err)
	}
	check("rename", "topic.renamed travel")
	for range 2 { // Archiving again changes nothing.
		if _, err := s.Archive(ctx, topic.Slug, true); err != nil {
			t.Fatal(err)
		}
	}
	check("archive", "topic.archived travel")
	if _, err := s.Archive(ctx, topic.Slug, false); err != nil {
		t.Fatal(err)
	}
	check("restore")
	if _, err := s.Rename(ctx, "missing", "Nothing"); err == nil {
		t.Fatal("renamed a missing topic")
	}
	if _, err := s.Archive(ctx, "missing", true); err == nil {
		t.Fatal("archived a missing topic")
	}
	if err := os.RemoveAll(chats.store.Root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chats.store.Root, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "Blocked"); err == nil {
		t.Fatal("expected filesystem failure")
	}
	if _, err := s.Rename(ctx, topic.Slug, "Blocked too"); err == nil {
		t.Fatal("expected filesystem failure")
	}
	check("failures")
}

func TestSeedResumesAfterFirstNoteWasSaved(t *testing.T) {
	s, chats := fixture(t)
	ctx := context.Background()
	if err := os.WriteFile(chats.store.Root, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Prepare(ctx); err == nil {
		t.Fatal("expected interrupted first seed")
	}
	first, err := s.Get("personal")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(chats.store.Root); err != nil {
		t.Fatal(err)
	}
	// A rename or archive before the retry must survive resumed seeding, too.
	if _, err := s.Rename(ctx, first.Slug, "Home"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Archive(ctx, first.Slug, true); err != nil {
		t.Fatal(err)
	}
	restarted := reopen(s, chats)
	if err := restarted.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	all, err := restarted.List(true)
	if err != nil || len(all) != 4 {
		t.Fatalf("resumed seed = %+v, %v", all, err)
	}
	got, err := restarted.Get(first.Slug)
	if err != nil || got.Title != "Home" || !got.Archived || got.SessionID != first.SessionID {
		t.Fatalf("reseed changed first topic = %+v, %v", got, err)
	}
}

func TestTopicRenameKeepsOtherMemoryAndMetadata(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	topic := mustCreate(t, s, "Travel")
	note, err := s.folder.Read(topic.Path)
	if err != nil {
		t.Fatal(err)
	}
	note.Body = "\n# Travel\n\nFlights booked.\n"
	if err := note.Set("x-owner-field", "keep this"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.folder.Save(ctx, note, memory.Source{By: "owner"}); err != nil {
		t.Fatal(err)
	}
	path, _, err := s.folder.Save(ctx, memory.Note{Place: "topics/" + topic.Slug, Type: "Note", Title: "Flight", Body: "Booked for March."}, memory.Source{By: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.folder.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(ctx, topic.Slug, "Journeys"); err != nil {
		t.Fatal(err)
	}
	after, err := s.folder.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before.Bytes()) != string(after.Bytes()) {
		t.Fatal("rename changed a topic's other note")
	}
	renamed, err := s.folder.Read(topic.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(renamed.Bytes()), "x-owner-field: keep this") || !strings.Contains(renamed.Body, "Flights booked.") || !strings.Contains(renamed.Body, "# Journeys") {
		t.Fatalf("rename lost content: %s", renamed.Bytes())
	}
}

// Any editor may change these files. One that cannot be read must not take the
// other topics, or any chat, away from the owner.
func TestUnreadableOrMissingNoteLeavesOtherTopicsAndEveryChat(t *testing.T) {
	s, chats := fixture(t)
	ctx := context.Background()
	if err := s.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	travel, err := s.Get("travel")
	if err != nil {
		t.Fatal(err)
	}
	member, side := uuid.NewString(), uuid.NewString()
	for _, id := range []string{member, side} {
		if err := chats.EnsureTopicChat(ctx, id, "Chat", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.MoveChat(ctx, member, travel.Slug); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.folder.Root(), filepath.FromSlash(travel.Path))
	good, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.Get("work")
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string) {
		t.Helper()
		restarted := reopen(s, chats)
		if err := restarted.Prepare(ctx); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		list, err := restarted.List(true)
		if err != nil || len(list) != 3 {
			t.Fatalf("%s: topics = %+v, %v", name, list, err)
		}
		for _, id := range []string{member, side, travel.SessionID, work.SessionID} {
			if ok, err := restarted.ChatVisible(id); err != nil || !ok {
				t.Fatalf("%s: chat %s = %v, %v", name, id, ok, err)
			}
		}
		if slug, err := restarted.ChatTopic(member); err != nil || slug != "" {
			t.Fatalf("%s: chat is in topic %q, %v", name, slug, err)
		}
	}
	for name, text := range map[string]string{
		"broken front matter": "---\ntitle: [Travel\n---\n",
		"invalid chat":        "---\ntype: Topic\ntitle: Travel\nx-session: night-trains\n---\n",
	} {
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		check(name)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	check("missing note")
	// Copying a topic's folder by hand gives two notes with the same chat.
	copied := filepath.Join(s.folder.Root(), "topics", "work-copy", "topic.md")
	if err := os.MkdirAll(filepath.Dir(copied), 0700); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join(s.folder.Root(), filepath.FromSlash(work.Path)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copied, original, 0600); err != nil {
		t.Fatal(err)
	}
	check("copied note")
	if slug, err := s.ChatTopic(work.SessionID); err != nil || slug != work.Slug {
		t.Fatalf("the copy took the chat: %q, %v", slug, err)
	}
	if err := os.WriteFile(file, good, 0600); err != nil {
		t.Fatal(err)
	}
	if slug, err := s.ChatTopic(member); err != nil || slug != travel.Slug {
		t.Fatalf("repaired note lost its chat: %q, %v", slug, err)
	}
}
