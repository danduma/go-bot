package connectors

import (
	"testing"

	"kami/internal/approvals"
)

// A duty can ask for more approval than the connection does, never for less.
func TestADutyCanAskMoreThanItsConnection(t *testing.T) {
	d := newDesk(t)
	duty := Scope{All: true, AskFirst: true, Origin: approvals.Origin{Chat: "marketing", Duty: "topics/marketing/duties/posts.md"}}
	write, read := Write, ReadOnly
	if _, err := d.Update(t.Context(), "todoist", Input{Access: &write}); err != nil {
		t.Fatal(err)
	}
	r := d.ask(t, duty, deleteTask)
	if r.Chat != "marketing" || r.Duty != duty.Origin.Duty {
		t.Fatalf("%+v", r)
	}
	d.allow(t, r)
	if done := <-d.reports; done.ID != r.ID || len(d.sent()) != 1 {
		t.Fatalf("%+v %v", done, d.sent())
	}
	duty.AskFirst = false
	if _, err := d.call(t, duty, deleteTask); err != nil || len(d.sent()) != 2 {
		t.Fatal("the connection's own choice no longer holds", err, d.sent())
	}
	duty.AskFirst = true
	if _, err := d.Update(t.Context(), "todoist", Input{Access: &read}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.call(t, duty, deleteTask); err == nil || len(d.sent()) != 2 {
		t.Fatal("a duty got past a connection that only reads", err)
	}
}
