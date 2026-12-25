package approvals

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/internal/cards"
)

// desk is a service with one kind of action, "send", which writes what it sends
// to a real file. It stands for the account that is changed.
type desk struct {
	*Service
	t       *testing.T
	path    string
	reports chan Request
}

func openDesk(t *testing.T, path string, send Action) *desk {
	t.Helper()
	d := &desk{t: t, path: path, reports: make(chan Request, 50)}
	service, err := Open(Options{Path: path, Report: func(_ context.Context, r Request) error {
		d.reports <- r
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	d.Service = service
	if send == nil {
		send = d.send
	}
	service.Register("send", send)
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	return d
}

func newDesk(t *testing.T, send Action) *desk {
	t.Helper()
	d := openDesk(t, filepath.Join(t.TempDir(), "state", "approvals.sqlite"), send)
	d.start()
	return d
}

func (d *desk) start() {
	d.t.Helper()
	if err := d.Start(); err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) reopen() *desk {
	d.t.Helper()
	if err := d.Close(context.Background()); err != nil {
		d.t.Fatal(err)
	}
	return openDesk(d.t, d.path, nil)
}

func appendLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line + "\n")
	return errors.Join(err, f.Close())
}

func (d *desk) send(_ context.Context, r Request) (string, error) {
	return "Sent.", appendLine(d.path+".sent", string(r.Payload))
}

func (d *desk) sent() string {
	d.t.Helper()
	data, err := os.ReadFile(d.path + ".sent")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		d.t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func mail(chat, text string) Draft {
	return Draft{Kind: "send", Origin: Origin{Chat: chat, Task: "task-1", Connection: "gmail"},
		Card: Card{Title: "Send an email", Reason: "Ann asked for it", Detail: "To: ann@example.com\n\n" + text, Payload: []byte(text)}}
}

func (d *desk) ask(draft Draft) Request {
	d.t.Helper()
	r, err := d.Create(draft)
	if err != nil {
		d.t.Fatal(err)
	}
	if r.State != Waiting || r.Hash == "" {
		d.t.Fatalf("created: %+v", r)
	}
	return r
}

func (d *desk) allow(r Request) {
	d.t.Helper()
	if _, err := d.Answer(r.ID, r.Hash, true); err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) reported(state string) Request {
	d.t.Helper()
	select {
	case r := <-d.reports:
		if r.State != state {
			d.t.Fatalf("reported %s (%s), want %s", r.State, r.Outcome, state)
		}
		return r
	case <-time.After(10 * time.Second):
		d.t.Fatalf("no report of %s", state)
		return Request{}
	}
}

func (d *desk) silent() {
	d.t.Helper()
	if err := d.Close(context.Background()); err != nil { // Waits for all work.
		d.t.Fatal(err)
	}
	select {
	case r := <-d.reports:
		d.t.Fatalf("unexpected report: %+v", r)
	default:
	}
}

func (d *desk) state(id string) Request {
	d.t.Helper()
	r, err := d.Get(id)
	if err != nil {
		d.t.Fatal(err)
	}
	return r
}

func TestTwoDevicesAllowAndOneChangeIsMade(t *testing.T) {
	d := newDesk(t, nil)
	r := d.ask(mail("travel", "Hello"))
	if d.sent() != "" {
		t.Fatal("sent before the owner answered")
	}
	var devices sync.WaitGroup
	for range 8 {
		devices.Go(func() {
			// A repeated tap is not an error: the first one did what was wanted.
			if _, err := d.Answer(r.ID, r.Hash, true); err != nil {
				t.Error(err)
			}
		})
	}
	devices.Wait()
	done := d.reported(Done)
	if done.Outcome != "Sent." || done.Chat != "travel" || done.Task != "task-1" || done.AnsweredBy != ByButton {
		t.Fatalf("reported: %+v", done)
	}
	if d.sent() != "Hello" {
		t.Fatalf("sent %q", d.sent())
	}
	again := d.reopen()
	again.start()
	again.silent()
	if again.sent() != "Hello" {
		t.Fatalf("sent again after a restart: %q", again.sent())
	}
}

func TestTwoDevicesDisagreeAndTheFirstCounts(t *testing.T) {
	d := newDesk(t, nil)
	for i := range 20 {
		r := d.ask(mail("travel", fmt.Sprint("mail ", i)))
		var devices sync.WaitGroup
		errs := make([]error, 2)
		for n, allow := range []bool{true, false} {
			devices.Go(func() { _, errs[n] = d.Answer(r.ID, r.Hash, allow) })
		}
		devices.Wait()
		allowed := errs[0] == nil
		if allowed == (errs[1] == nil) || !errors.Is(errors.Join(errs...), ErrAnswered) {
			t.Fatalf("answers: %v", errs)
		}
		want := Refused
		if allowed {
			want = Done
		}
		d.reported(want)
		if strings.Contains(d.sent()+"\n", string(r.Payload)+"\n") != allowed {
			t.Fatalf("allowed %t, sent %q", allowed, d.sent())
		}
	}
}

func TestAnswerCountsOnlyForTheCardThatWasShown(t *testing.T) {
	d := newDesk(t, nil)
	old := d.ask(mail("travel", "First draft"))
	card := old.Card
	card.Payload = []byte("Second draft") // The payload alone makes another version.
	next, err := d.Revise(old.ID, old.Hash, card)
	if err != nil {
		t.Fatal(err)
	}
	if next.Hash == old.Hash || next.ID != old.ID {
		t.Fatalf("revised: %+v", next)
	}
	for _, allow := range []bool{true, false} {
		if now, err := d.Answer(old.ID, old.Hash, allow); !errors.Is(err, ErrChanged) || now.Hash != next.Hash {
			t.Fatalf("answer to the old card: %+v %v", now, err)
		}
	}
	if _, err := d.Revise(old.ID, old.Hash, old.Card); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	if d.sent() != "" || d.state(old.ID).State != Waiting {
		t.Fatal("an answer to the old card counted")
	}
	d.allow(next)
	d.reported(Done)
	if d.sent() != "Second draft" {
		t.Fatalf("sent %q", d.sent())
	}
	if _, err := d.Revise(old.ID, next.Hash, old.Card); !errors.Is(err, ErrAnswered) {
		t.Fatal(err)
	}
	if _, err := d.Answer("missing", old.Hash, true); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

// editMail replaces the text of a request made by mail.
func editMail(r Request, text cards.DraftText) (Card, error) {
	if text.To == "" {
		return Card{}, cards.ErrAddress
	}
	card := r.Card
	card.Detail, card.Payload = "To: "+text.To+"\n\n"+text.Body, []byte(string(r.Payload)+" -> "+text.Body)
	return card, nil
}

func TestTheOwnersEditIsSavedAndAllowedInOneStep(t *testing.T) {
	d := openDesk(t, filepath.Join(t.TempDir(), "approvals.sqlite"), nil)
	d.RegisterEdit("send", editMail)
	r := d.ask(mail("travel", "Hello"))
	d.ask(mail("work", "Other"))
	if list, err := d.WaitingIn("travel"); err != nil || len(list) != 1 || list[0].ID != r.ID || string(list[0].Payload) != "Hello" {
		t.Fatalf("waiting in the chat: %+v %v", list, err)
	}
	text := cards.DraftText{To: "bo@example.com", Body: "Hello, Bo"}
	if now, err := d.AnswerEdited(r.ID, "older", text); !errors.Is(err, ErrChanged) || now.Hash != r.Hash {
		t.Fatalf("an edit of an older card: %+v %v", now, err)
	}
	if _, err := d.AnswerEdited(r.ID, r.Hash, cards.DraftText{Body: "Hello"}); !errors.Is(err, cards.ErrAddress) {
		t.Fatal(err)
	}
	if now := d.state(r.ID); now.State != Waiting || now.Hash != r.Hash || now.Detail != r.Detail {
		t.Fatalf("an edit that does not count changed the request: %+v", now)
	}
	got, err := d.AnswerEdited(r.ID, r.Hash, text)
	if err != nil || got.State != Allowed || got.AnsweredBy != ByButton || got.Hash == r.Hash || !strings.Contains(got.Detail, "Hello, Bo") {
		t.Fatalf("%+v %v", got, err)
	}
	if list, err := d.WaitingIn("travel"); err != nil || len(list) != 0 {
		t.Fatalf("still waiting: %+v %v", list, err)
	}

	// The Host restarts before it is sent: the edit goes out, once.
	d = d.reopen()
	d.RegisterEdit("send", editMail)
	d.start()
	d.reported(Done)
	// The client did not get the answer and sends the same again.
	if again, err := d.AnswerEdited(r.ID, r.Hash, text); err != nil || again.State != Done {
		t.Fatalf("the same answer again: %+v %v", again, err)
	}
	// Another text was not sent, and the client has to hear that.
	if _, err := d.AnswerEdited(r.ID, r.Hash, cards.DraftText{To: "bo@example.com", Body: "Bye"}); !errors.Is(err, ErrAnswered) {
		t.Fatal(err)
	}
	if d.sent() != "Hello -> Hello, Bo" {
		t.Fatalf("sent %q", d.sent())
	}
}

func TestTwoDevicesSendDifferentEditsAndTheFirstCounts(t *testing.T) {
	d := newDesk(t, nil)
	d.RegisterEdit("send", editMail)
	r := d.ask(mail("travel", "Hello"))
	var devices sync.WaitGroup
	var mu sync.Mutex
	counted := []string{}
	for i := range 8 {
		devices.Go(func() {
			text := cards.DraftText{To: "ann@example.com", Body: fmt.Sprint("Edit ", i)}
			_, err := d.AnswerEdited(r.ID, r.Hash, text)
			if err != nil && !errors.Is(err, ErrAnswered) {
				t.Error(err)
			}
			if err == nil {
				mu.Lock()
				counted = append(counted, "Hello -> "+text.Body)
				mu.Unlock()
			}
		})
	}
	devices.Wait()
	d.reported(Done)
	if len(counted) != 1 || d.sent() != counted[0] {
		t.Fatalf("sent %q, told %q", d.sent(), counted)
	}
}

func TestRequestWaitsThroughARestart(t *testing.T) {
	d := newDesk(t, nil)
	r := d.ask(mail("travel", "Hello"))
	d = d.reopen()
	d.start()
	list, err := d.Waiting()
	if err != nil || len(list) != 1 || list[0].ID != r.ID || list[0].Hash != r.Hash || list[0].Detail != r.Detail || !reflect.DeepEqual(list[0].Origin, r.Origin) {
		t.Fatalf("after a restart: %+v %v", list, err)
	}
	if info, err := os.Stat(d.path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	d.allow(r)
	d.reported(Done)
	if list, err = d.Waiting(); err != nil || len(list) != 0 || d.sent() != "Hello" {
		t.Fatalf("%+v %v %q", list, err, d.sent())
	}
}

// savedBefore is the file of a Host from before requests said AskFirst, with one that
// waits for the owner and one that was allowed but not begun.
const savedBefore = `
CREATE TABLE requests (
	id TEXT PRIMARY KEY, kind TEXT NOT NULL,
	chat TEXT NOT NULL, task TEXT NOT NULL, job TEXT NOT NULL, duty TEXT NOT NULL, connection TEXT NOT NULL,
	title TEXT NOT NULL, reason TEXT NOT NULL, detail TEXT NOT NULL, payload BLOB, hash TEXT NOT NULL,
	state TEXT NOT NULL, answered_by TEXT NOT NULL DEFAULT '', outcome TEXT NOT NULL DEFAULT '',
	created INTEGER NOT NULL, shown INTEGER NOT NULL, answered INTEGER NOT NULL DEFAULT 0,
	started INTEGER NOT NULL DEFAULT 0, finished INTEGER NOT NULL DEFAULT 0, reported INTEGER NOT NULL DEFAULT 0);
CREATE INDEX requests_state ON requests(state);
CREATE TABLE settings (name TEXT PRIMARY KEY, value INTEGER NOT NULL);
INSERT INTO requests(id,kind,chat,task,job,duty,connection,title,reason,detail,payload,hash,state,created,shown) VALUES
	('waits','send','work','','','posts.md','','Send the first','','To: a@example.com',CAST('first' AS BLOB),'h1','waiting',1,1),
	('allowed','send','work','','','','','Send the second','','To: b@example.com',CAST('second' AS BLOB),'h2','allowed',2,2);
INSERT INTO settings VALUES('typed_yes',1);
`

func TestRequestsSavedBeforeAskFirstAreKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.sqlite")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(savedBefore); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	d := openDesk(t, path, nil)
	d.start()
	if r := d.reported(Done); r.ID != "allowed" || d.sent() != "second" {
		t.Fatalf("reported %+v, sent %q", r, d.sent())
	}
	if on, err := d.TypedYes(); err != nil || !on {
		t.Fatalf("typed yes = %v, %v", on, err)
	}
	waiting, err := d.Waiting()
	if err != nil || len(waiting) != 1 || waiting[0].ID != "waits" || waiting[0].Duty != "posts.md" || waiting[0].AskFirst {
		t.Fatalf("waiting = %+v, %v", waiting, err)
	}
	asked := d.ask(with(mail("work", "third"), Origin{Chat: "work", Duty: "posts.md", AskFirst: true, Duties: []string{"news.md", "posts.md"}}))
	d.allow(waiting[0])
	if r := d.reported(Done); r.ID != "waits" || d.sent() != "second\nfirst" {
		t.Fatalf("reported %+v, sent %q", r, d.sent())
	}

	d = d.reopen()
	d.start()
	if r := d.state(asked.ID); r.State != Waiting || !r.AskFirst || !slices.Equal(r.Duties, []string{"news.md", "posts.md"}) {
		t.Fatalf("after a restart: %+v", r)
	}
	d.allow(asked)
	if r := d.reported(Done); r.ID != asked.ID || !r.AskFirst {
		t.Fatalf("reported %+v", r)
	}
}

// The Host stopped after the owner's tap and before it began. Nothing was sent,
// so the owner need not be asked again.
func TestAllowedButNotBegunIsCarriedOutAfterARestart(t *testing.T) {
	d := openDesk(t, filepath.Join(t.TempDir(), "approvals.sqlite"), nil)
	r := d.ask(mail("travel", "Hello"))
	d.allow(r)
	if d.sent() != "" {
		t.Fatal("carried out before Start")
	}
	d = d.reopen()
	d.start()
	d.reported(Done)
	if d.sent() != "Hello" {
		t.Fatalf("sent %q", d.sent())
	}
}

func TestHostDiesInTheMiddle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.sqlite")
	command := exec.Command(os.Args[0], "-test.run=^TestDyingHostHelper$")
	command.Env = append(os.Environ(), "KAMI_TEST_APPROVALS="+path)
	var exit *exec.ExitError
	if output, err := command.CombinedOutput(); !errors.As(err, &exit) || exit.ExitCode() != 42 {
		t.Fatalf("helper: %v %s", err, output)
	}
	d := openDesk(t, path, nil)
	d.start()
	r := d.reported(Unclear)
	if d.sent() != "Hello" || r.Outcome == "" || r.AnsweredBy != ByButton {
		t.Fatalf("sent %q, reported %+v", d.sent(), r)
	}
	if now, err := d.Answer(r.ID, r.Hash, false); !errors.Is(err, ErrAnswered) || now.State != Unclear {
		t.Fatalf("%+v %v", now, err)
	}
	d = d.reopen()
	d.start()
	d.silent()
	if d.sent() != "Hello" {
		t.Fatalf("tried again: %q", d.sent())
	}
}

func TestDyingHostHelper(t *testing.T) {
	path := os.Getenv("KAMI_TEST_APPROVALS")
	if path == "" {
		t.Skip("started by TestHostDiesInTheMiddle")
	}
	d := openDesk(t, path, func(_ context.Context, r Request) (string, error) {
		if err := appendLine(path+".sent", string(r.Payload)); err != nil {
			t.Error(err)
		}
		os.Exit(42)
		return "", nil
	})
	d.start()
	d.allow(d.ask(mail("travel", "Hello")))
	time.Sleep(10 * time.Second)
	t.Fatal("still alive")
}

func TestOutcomes(t *testing.T) {
	for _, c := range []struct {
		err            error
		state, outcome string
	}{
		{nil, Done, "Sent."},
		{fmt.Errorf("%w: the address is unknown", ErrNotMade), Failed, "the address is unknown"},
		{errors.New("connection reset"), Unclear, "connection reset"},
	} {
		d := newDesk(t, func(context.Context, Request) (string, error) { return "Sent.", c.err })
		r := d.ask(mail("travel", "Hello"))
		d.allow(r)
		if got := d.reported(c.state); !strings.Contains(got.Outcome, c.outcome) || got.FinishedAt == 0 {
			t.Errorf("%v: %+v", c.err, got)
		}
		// What was sent need not be kept once it can no longer be sent.
		var left int
		if err := d.db.QueryRow("SELECT count(*) FROM requests WHERE payload IS NOT NULL").Scan(&left); err != nil || left != 0 {
			t.Errorf("%d payloads left, %v", left, err)
		}
	}
}

func TestStoppingTheHostInterruptsAnAction(t *testing.T) {
	begun := make(chan struct{})
	d := newDesk(t, func(ctx context.Context, _ Request) (string, error) {
		close(begun)
		<-ctx.Done()
		return "", ctx.Err()
	})
	r := d.ask(mail("travel", "Hello"))
	d.allow(r)
	<-begun
	if err := d.Withdraw(Origin{Chat: "travel"}, "The task was stopped."); err != nil {
		t.Fatal(err)
	}
	if now := d.state(r.ID); now.State != Allowed {
		t.Fatalf("withdrew what had begun: %+v", now)
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if err := d.Close(stopped); err != nil {
		t.Fatal(err)
	}
	again := openDesk(t, d.path, nil)
	if now := again.state(r.ID); now.State != Unclear {
		t.Fatalf("%+v", now)
	}
}

func TestActionThatIsGoneFails(t *testing.T) {
	d := openDesk(t, filepath.Join(t.TempDir(), "approvals.sqlite"), nil)
	d.allow(d.ask(mail("travel", "Hello")))
	if err := d.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	reports := make(chan Request, 1)
	service, err := Open(Options{Path: d.path, Report: func(_ context.Context, r Request) error { reports <- r; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close(context.Background())
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-reports:
		if r.State != Failed {
			t.Fatalf("%+v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no report")
	}
}

func TestOutcomeIsReportedUntilItArrives(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.sqlite")
	var tries []string
	reached := make(chan struct{})
	service, err := Open(Options{Path: path, Report: func(_ context.Context, r Request) error {
		tries = append(tries, r.ID) // Reports are made one at a time.
		if len(tries) == 1 {
			return errors.New("the chat is busy")
		}
		close(reached)
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	service.retryAfter = time.Millisecond
	service.Register("send", func(context.Context, Request) (string, error) { return "Sent.", nil })
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	r, err := service.Create(mail("travel", "Hello"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Answer(r.ID, r.Hash, false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("not tried again")
	}
	if err := service.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(tries) != 2 || tries[1] != r.ID {
		t.Fatalf("tries: %v", tries)
	}
	d := openDesk(t, path, nil)
	d.start()
	d.silent()
}

func TestWithdraw(t *testing.T) {
	d := newDesk(t, nil)
	drafts := map[string]Draft{"task": mail("travel", "a"), "connection": mail("travel", "b"), "chat": mail("work", "c"), "kept": mail("travel", "d")}
	drafts["task"] = with(drafts["task"], Origin{Chat: "travel", Task: "task-2", Connection: "gmail"})
	drafts["connection"] = with(drafts["connection"], Origin{Chat: "travel", Task: "task-1", Connection: "slack"})
	asked := map[string]Request{}
	for name, draft := range drafts {
		asked[name] = d.ask(draft)
	}
	if err := d.Withdraw(Origin{}, "Everything"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no filter: %v", err)
	}
	for name, which := range map[string]Origin{"task": {Chat: "travel", Task: "task-2"}, "connection": {Connection: "slack"}, "chat": {Chat: "work"}} {
		if err := d.Withdraw(which, "It is no longer needed."); err != nil {
			t.Fatal(err)
		}
		r := d.reported(Refused)
		if r.ID != asked[name].ID || r.AnsweredBy != ByWithdrawal || r.Outcome != "It is no longer needed." {
			t.Fatalf("%s: %+v", name, r)
		}
		// The owner is told that it is gone, whichever button they press.
		for _, allow := range []bool{true, false} {
			if _, err := d.Answer(r.ID, r.Hash, allow); !errors.Is(err, ErrAnswered) {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}
	list, err := d.Waiting()
	if err != nil || len(list) != 1 || list[0].ID != asked["kept"].ID || d.sent() != "" {
		t.Fatalf("%+v %v %q", list, err, d.sent())
	}
}

func with(d Draft, origin Origin) Draft { d.Origin = origin; return d }

func TestTypedYes(t *testing.T) {
	d := newDesk(t, nil)
	typed := func(chat, text string, at time.Time) bool {
		t.Helper()
		_, ok, err := d.AnswerTyped(chat, text, at)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	first := d.ask(mail("travel", "Hello"))
	now := time.UnixMilli(first.ShownAt).Add(time.Second)
	if typed("travel", "yes", now) {
		t.Fatal("a typed yes counts although the setting is off")
	}
	if err := d.SetTypedYes(true); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"> yes", "yes please", "“yes”", "no", "", "Kami: yes", "yes\nyes", "yes?"} {
		if typed("travel", text, now) {
			t.Errorf("%q counts as yes", text)
		}
	}
	if typed("work", "yes", now) || typed("travel", "yes", time.UnixMilli(first.ShownAt).Add(-time.Second)) {
		t.Fatal("a yes in another chat or before the request counts")
	}
	second := d.ask(mail("travel", "Second"))
	d.ask(mail("work", "Elsewhere"))
	if typed("travel", "yes", now.Add(time.Hour)) {
		t.Fatal("a yes counts with two requests waiting")
	}
	if _, err := d.Answer(second.ID, second.Hash, false); err != nil {
		t.Fatal(err)
	}
	d.reported(Refused)
	if !typed("travel", " Yes. ", now) {
		t.Fatal("the only request in this chat was not allowed")
	}
	if r := d.reported(Done); r.ID != first.ID || r.AnsweredBy != ByTyping || d.sent() != "Hello" {
		t.Fatalf("%+v %q", r, d.sent())
	}
	for _, word := range []string{"YES", "是", "是的。", "Sí", "sim", "Oui !", "Ja!", "はい", "네", "예"} {
		r := d.ask(mail("travel", word))
		if !typed("travel", word, time.UnixMilli(r.ShownAt)) {
			t.Fatalf("%q does not count as yes", word)
		}
		d.reported(Done)
	}
	d = d.reopen()
	if on, err := d.TypedYes(); err != nil || !on {
		t.Fatalf("the setting was lost: %t %v", on, err)
	}
}

func TestChangedSeesEveryStepInOrder(t *testing.T) {
	var mu sync.Mutex
	steps := []string{}
	reported := make(chan struct{})
	service, err := Open(Options{Path: filepath.Join(t.TempDir(), "approvals.sqlite"),
		Changed: func(r Request, added bool) {
			mu.Lock()
			defer mu.Unlock()
			steps = append(steps, fmt.Sprint(r.State, " ", added))
		},
		Report: func(context.Context, Request) error { close(reported); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close(context.Background())
	service.Register("send", func(context.Context, Request) (string, error) { return "Sent.", nil })
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	r, err := service.Create(mail("travel", "Hello"))
	if err != nil {
		t.Fatal(err)
	}
	r.Card.Reason = "Ann asked twice"
	if r, err = service.Revise(r.ID, r.Hash, r.Card); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Answer(r.ID, r.Hash, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reported:
	case <-time.After(10 * time.Second):
		t.Fatal("no report")
	}
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(steps, ", "); got != "waiting true, waiting false, allowed false, done false" {
		t.Fatal(got)
	}
}

func TestCreateNeedsAnActionAChatAndATitle(t *testing.T) {
	d := newDesk(t, nil)
	for name, spoil := range map[string]func(*Draft){
		"kind":  func(in *Draft) { in.Kind = "unknown" },
		"chat":  func(in *Draft) { in.Chat = "" },
		"title": func(in *Draft) { in.Title = " " },
	} {
		draft := mail("travel", "Hello")
		spoil(&draft)
		if _, err := d.Create(draft); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
