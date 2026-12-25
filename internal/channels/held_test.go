package channels

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"kami/internal/approvals"
)

func TestAPostWaitsForTheOwner(t *testing.T) {
	f := newFixture(t)
	reports := make(chan approvals.Request, 10)
	desk, err := approvals.Open(approvals.Options{Path: filepath.Join(t.TempDir(), "approvals.sqlite"), Report: func(_ context.Context, r approvals.Request) error {
		reports <- r
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = desk.Close(context.Background()) })
	f.service.Close()
	f.options.Approvals = desk
	f.start()
	if err := desk.Start(); err != nil {
		t.Fatal(err)
	}
	reported := func(state string) approvals.Request {
		t.Helper()
		select {
		case r := <-reports:
			if r.State != state {
				t.Fatalf("want %s: %+v", state, r)
			}
			return r
		case <-time.After(20 * time.Second):
			t.Fatal("no report")
			return approvals.Request{}
		}
	}
	ch := f.activate()
	duty := approvals.Origin{Chat: "main", Duty: "news"}
	ask := func(text string) approvals.Request {
		t.Helper()
		out, err := f.service.HeldOwnerTools(duty, true)[0].Execute(t.Context(), []byte(`{"action":"post","channel":"`+ch.ID+`","text":"`+text+`"}`))
		if err != nil || out != approvals.WaitText {
			t.Fatal(out, err)
		}
		list, err := desk.Waiting()
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		return list[0]
	}
	r := ask("We are closed today.")
	if r.Chat != "main" || r.Duty != "news" || r.Detail != "We are closed today." || r.Title != `Post in "Support" on Telegram?` || f.count("-5") != 0 {
		t.Fatalf("%+v", r)
	}
	if _, err := desk.Answer(r.ID, r.Hash, true); err != nil {
		t.Fatal(err)
	}
	reported(approvals.Done)
	f.expect("-5", "We are closed today.")

	// An ordinary reply is not held.
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: bob, Text: "@kami hello", ToMe: true})
	f.expect("-5", "hello")

	if _, err := f.service.HeldOwnerTools(duty, true)[0].Execute(t.Context(), []byte(`{"action":"configure","channel":"`+ch.ID+`","reply":"all"}`)); err == nil {
		t.Error("background work changed a channel")
	}
	f.idle("-5")
	sent := f.count("-5")
	ask("Too late.")
	if err := f.service.RemoveChannel(t.Context(), ch.ID); err != nil {
		t.Fatal(err)
	}
	if r := reported(approvals.Refused); r.AnsweredBy != approvals.ByWithdrawal {
		t.Errorf("%+v", r)
	}
	if f.count("-5") != sent {
		t.Error("a withdrawn post was sent")
	}
}
