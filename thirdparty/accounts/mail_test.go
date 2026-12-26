package accounts

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"kami/internal/testsupport/mailserver"
)

// encoded is ordinary mail: an encoded subject, a quoted-printable part in Latin-1,
// its HTML twin, and an attachment.
const encoded = `Received: from a.example (a.example [192.0.2.1])
	by mx.example.com; Tue, 1 Dec 2026 10:00:05 +0000
Date: Mon, 30 Nov 2026 09:00:00 +0000
From: =?UTF-8?Q?Ana_Gr=C3=BCn?= <ana@example.com>
To: me@example.com
Subject: =?ISO-8859-1?Q?Gr=FC=DFe_aus_K=F6ln?=
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="out"

--out
Content-Type: multipart/alternative; boundary="in"

--in
Content-Type: text/plain; charset=iso-8859-1
Content-Transfer-Encoding: quoted-printable

Der Vertrag f=FCr M=FCller ist fer=
tig.
.Punkt
--in
Content-Type: text/html; charset=utf-8

<p>HTML twin</p>
--in--
--out
Content-Type: application/pdf; name="=?UTF-8?B?UGzDpG5lLnBkZg==?="
Content-Disposition: attachment
Content-Transfer-Encoding: base64

UERG
--out--
`

const htmlOnly = `Date: Wed, 2 Dec 2026 09:00:00 +0000
From: shop@example.com
To: me@example.com
Subject: Order
Content-Type: text/html; charset=utf-8
Content-Transfer-Encoding: base64

PHN0eWxlPnh7fTwvc3R5bGU+PHA+UGFyY2VsICZhbXA7IGludm9pY2U8L3A+
`

func plain(subject, text string) string {
	return "From: a@example.com\nTo: me@example.com\nSubject: " + subject + "\n\n" + text + "\n"
}

func mailClient(t *testing.T, id string, server interface{ Values() map[string]string }) *Client {
	t.Helper()
	service, ok := Find(id)
	if !ok {
		t.Fatal(id)
	}
	c := &Client{Service: service, Values: server.Values()}
	t.Cleanup(c.Close)
	return c
}

func checkEncoded(t *testing.T, item Item) {
	t.Helper()
	if item.Title != "Grüße aus Köln" || item.Author != "Ana Grün <ana@example.com>" {
		t.Errorf("headers: %q from %q", item.Title, item.Author)
	}
	for _, want := range []string{"To: me@example.com", "Der Vertrag für Müller ist fertig.", "\n.Punkt", "[attachment: Pläne.pdf]"} {
		if !strings.Contains(item.Text, want) {
			t.Errorf("%q is missing in %q", want, item.Text)
		}
	}
	if strings.Contains(item.Text, "HTML twin") || strings.Contains(item.Text, "UERG") {
		t.Errorf("too much text: %q", item.Text)
	}
}

func TestIMAPReadsWithoutChanging(t *testing.T) {
	server := mailserver.StartIMAP(t, nil)
	for _, folder := range []string{"Work/Übung", "Spam", "Trash"} {
		if err := server.Create(folder, nil); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	server.Deliver(t, "INBOX", encoded, now.Add(-3*time.Hour))
	server.Deliver(t, "INBOX", plain("Ancient", "old"), now.AddDate(-2, 0, 0))
	server.Deliver(t, "INBOX", htmlOnly, now.Add(-time.Hour))
	server.Deliver(t, "Work/Übung", plain("Elsewhere", "in a folder"), now.Add(-2*time.Hour))
	server.Deliver(t, "Spam", plain("Prize", "won"), now)
	server.Deliver(t, "Trash", plain("Gone", "deleted"), now)

	c := mailClient(t, "imap", server)
	c.TLS = server.Trust
	first := collect(t, c, "mail")
	c.Close()
	if len(first) != 3 || first[0].Title != "Order" || first[1].Title != "Elsewhere" || !first[2].At.Equal(now.Add(-3*time.Hour)) {
		t.Fatalf("listed: %+v", first)
	}
	checkEncoded(t, first[2])
	if !strings.Contains(first[0].Text, "Parcel & invoice") {
		t.Errorf("html: %q", first[0].Text)
	}
	server.Deliver(t, "INBOX", plain("Fresh", "new"), now)
	second := collect(t, c, "mail")
	if len(second) != 4 || second[0].Title != "Fresh" {
		t.Fatalf("after a delivery: %+v", second)
	}
	for i, item := range first {
		if second[i+1].ID != item.ID || second[i+1].Version != item.Version {
			t.Errorf("%q became %q", item.ID, second[i+1].ID)
		}
	}
	status, err := server.Status("INBOX", &imap.StatusOptions{NumUnseen: true, NumMessages: true})
	if err != nil || *status.NumUnseen != 4 || *status.NumMessages != 4 {
		t.Errorf("the mailbox changed: %+v %v", status, err)
	}
	for _, command := range []string{" STORE ", " EXPUNGE", " SELECT ", " APPEND ", " MOVE "} {
		if strings.Contains(server.Sent(), command) {
			t.Error("sent", command)
		}
	}
}

// Gmail lists each message in "All Mail" and again under its labels.
func TestIMAPReadsAllMailOnce(t *testing.T) {
	server := mailserver.StartIMAP(t, map[string]imap.MailboxAttr{"INBOX": imap.MailboxAttrHasNoChildren, "[Gmail]/All Mail": imap.MailboxAttrAll, "Old": imap.MailboxAttrHasNoChildren})
	if err := server.Create("[Gmail]/All Mail", nil); err != nil {
		t.Fatal(err)
	}
	server.Deliver(t, "INBOX", plain("Same", "x"), time.Now())
	server.Deliver(t, "[Gmail]/All Mail", plain("Same", "x"), time.Now())
	c := mailClient(t, "imap", server)
	c.TLS = server.Trust
	if items := collect(t, c, "mail"); len(items) != 1 || !strings.HasPrefix(items[0].ID, "[Gmail]/All Mail/") {
		t.Fatalf("%+v", items)
	}
}

func TestPOP3LeavesMailOnTheServer(t *testing.T) {
	server := mailserver.StartPOP3(t)
	server.Set("uid-a", encoded, "uid-b", htmlOnly)
	c := mailClient(t, "pop3", server)
	c.TLS = server.Trust
	items := collect(t, c, "mail")
	c.Close()
	if len(items) != 2 || items[0].ID != "uid-b" || items[1].ID != "uid-a" {
		t.Fatalf("listed: %+v", items)
	}
	checkEncoded(t, items[1])
	if want := time.Date(2026, 12, 1, 10, 0, 5, 0, time.UTC); !items[1].At.Equal(want) {
		t.Errorf("arrived %v", items[1].At)
	}
	// Deleting the first message elsewhere moves the others up. Identifiers stay.
	server.Set("uid-b", htmlOnly, "uid-c", plain("Third", "x"))
	items = collect(t, c, "mail")
	if len(items) != 2 || items[0].ID != "uid-c" || items[0].Title != "Third" || items[1].ID != "uid-b" || items[1].Title != "Order" {
		t.Fatalf("after changes: %+v", items)
	}
	c.Close()
	if sent := server.Sent(); strings.Contains(sent, "DELE") || strings.Count(sent, "QUIT") != 2 {
		t.Errorf("commands: %s", sent)
	}
}

// A message that breaks the connection must not take the others with it.
func TestMailContinuesAfterABrokenConnection(t *testing.T) {
	server := mailserver.StartPOP3(t)
	server.Set("one", plain("One", "x"), "bad", plain("Bad", "x"), "three", plain("Three", "x"))
	server.Hang("bad")
	c := mailClient(t, "pop3", server)
	c.TLS = server.Trust
	titles, failed := []string{}, 0
	if err := c.Service.Sources[0].List(t.Context(), c, func(item Item) error {
		if item.Fetch(t.Context(), &item) != nil {
			failed++
		}
		titles = append(titles, item.Title)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(titles, ",") != "Three,,One" || failed != 1 {
		t.Fatalf("read %q, %d failed", titles, failed)
	}
}

func TestMailSignInErrors(t *testing.T) {
	pop, inbox := mailserver.StartPOP3(t), mailserver.StartIMAP(t, nil)
	for id, server := range map[string]interface{ Values() map[string]string }{"imap": inbox, "pop3": pop} {
		c := mailClient(t, id, server)
		c.TLS = inbox.Trust
		if id == "pop3" {
			c.TLS = pop.Trust
		}
		if name, err := c.Service.Whoami(t.Context(), c); err != nil || name != "me@example.com on 127.0.0.1" {
			t.Errorf("%s: %q %v", id, name, err)
		}
		c.Values["password"] = "not-this-one"
		_, err := c.Service.Whoami(t.Context(), c)
		var refused *Error
		if !errors.As(err, &refused) || refused.Status != 401 || strings.Contains(err.Error(), "not-this-one") {
			t.Errorf("%s: wrong password: %v", id, err)
		}
		c.Values, c.TLS = server.Values(), nil
		if _, err := c.Service.Whoami(t.Context(), c); err == nil || !strings.Contains(err.Error(), "certificate") {
			t.Errorf("%s: unknown certificate: %v", id, err)
		}
	}
	pop.Refuse("[IN-USE] another program reads this mailbox")
	c := mailClient(t, "pop3", pop)
	c.TLS = pop.Trust
	_, err := c.Service.Whoami(t.Context(), c)
	var refused *Error
	if !errors.As(err, &refused) || refused.Status != 503 {
		t.Errorf("a busy mailbox is no wrong password: %v", err)
	}
}

func TestReadMailTakesWhatItCan(t *testing.T) {
	for name, test := range map[string]struct{ raw, want string }{
		"no headers":      {"just text\r\nwithout headers", "just text"},
		"unknown charset": {"Subject: S\r\nContent-Type: text/plain; charset=x-none\r\n\r\nstill here", "still here"},
		"cut multipart":   {"Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nthe start", "the start"},
		"html and footer": {"Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/html\r\n\r\n<p>the message</p>\r\n--b\r\nContent-Type: text/plain\r\n\r\nlist footer\r\n--b--\r\n", "the message"},
	} {
		var item Item
		readMail([]byte(test.raw), &item)
		if !strings.Contains(item.Text, test.want) {
			t.Errorf("%s: %q", name, item.Text)
		}
	}
}

func TestSilentMailServerIsGivenUp(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	for _, id := range []string{"imap", "pop3"} {
		service, _ := Find(id)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		c := &Client{Service: service, Values: map[string]string{"host": host, "port": port, "username": "me", "password": "p"}}
		if _, err := service.Whoami(ctx, c); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v", id, err)
		}
		cancel()
	}
	// The same after the encrypted connection stands, in the middle of an exchange.
	server := mailserver.StartPOP3(t)
	c := mailClient(t, "pop3", server)
	c.TLS = server.Trust
	m := openPOP3(c)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := m.do(ctx, func() error { _, err := m.reader.ReadLine(); return err }); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
}
