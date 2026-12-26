package apps

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestAnAppHasOneChatForItsWholeLife(t *testing.T) {
	s, path := testStore(t)
	var made []string
	s.MakeChat = func(_ context.Context, app App) error {
		if got, err := s.Get(t.Context(), app.ID); err != nil || got.Chat != app.Chat {
			t.Errorf("the chat was made before its App: %+v %v", got, err)
		}
		made = append(made, app.Title+" "+app.Chat)
		return nil
	}
	budget, err := s.Create(t.Context(), "Budget", "finance")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := s.Create(t.Context(), "Notes", "")
	if err != nil {
		t.Fatal(err)
	}
	if !validID(budget.Chat) || budget.Chat == notes.Chat || budget.Chat == budget.ID {
		t.Fatalf("chats %q and %q", budget.Chat, notes.Chat)
	}
	budget.Chat = notes.Chat // A client cannot give an App another chat.
	budget.Pinned = false
	if budget, err = s.Update(t.Context(), budget); err != nil || budget.Chat != ChatOf(budget.ID) {
		t.Fatalf("%+v %v", budget, err)
	}
	budget.Title = "Lisbon"
	if _, err := s.Update(t.Context(), budget); err != nil {
		t.Fatal(err)
	}
	if want := []string{"Budget " + budget.Chat, "Notes " + notes.Chat, "Lisbon " + budget.Chat}; !slices.Equal(made, want) {
		t.Fatalf("made %q, want %q", made, want)
	}
	if app, err := s.ByChat(t.Context(), budget.Chat); err != nil || app.ID != budget.ID {
		t.Fatalf("%+v %v", app, err)
	}
	if _, err := s.ByChat(t.Context(), budget.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path, s.projectsRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if app, err := again.ByChat(t.Context(), budget.Chat); err != nil || app.Title != "Lisbon" {
		t.Fatalf("%+v %v", app, err)
	}
}

func TestAnAppIsUsableWhenItsChatCouldNotBeMade(t *testing.T) {
	s, _ := testStore(t)
	s.MakeChat = func(context.Context, App) error { return errors.New("the disk is full") }
	app, err := s.Create(t.Context(), "Budget", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(t.Context(), app.ID); err != nil {
		t.Fatal(err)
	}
}

func TestDeletingAnAppRemovesItsChatAlsoOnARetry(t *testing.T) {
	s, _ := testStore(t)
	app, err := s.Create(t.Context(), "Budget", "")
	if err != nil {
		t.Fatal(err)
	}
	var dropped []string
	fail := errors.New("the chat is busy")
	s.DropChat = func(_ context.Context, id string) error {
		if _, err := s.List(t.Context()); err != nil { // The locks are free.
			t.Error(err)
		}
		dropped = append(dropped, id)
		return fail
	}
	if err := s.Delete(t.Context(), app.ID); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	fail = nil
	if err := s.Delete(t.Context(), app.ID); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(dropped, []string{app.ID, app.ID}) {
		t.Fatal(dropped)
	}
}
