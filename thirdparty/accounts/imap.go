package accounts

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-sasl"

	"kami/harness/clock"
)

// maxFolder is how many messages of one folder are listed. It is one more than a
// connection keeps, so that the connection notices that there are others.
const maxFolder = 5001

// imapMail reads a mailbox without changing it: folders are opened with EXAMINE and
// messages are fetched with PEEK, so they stay unread.
type imapMail struct {
	mailSession
	server *imapclient.Client
	// folder is the open one.
	folder   string
	validity uint32
}

type imapMessage struct {
	folder   string
	validity uint32
	uid      imap.UID
	at       time.Time
}

func openIMAP(c *Client) *imapMail {
	m := &imapMail{}
	m.client, m.signIn = c, m.login
	m.quit = func() { _ = m.server.Logout().Wait() }
	c.mail = &m.mailSession
	return m
}

func (m *imapMail) login(conn net.Conn) error {
	m.server, m.folder = imapclient.New(conn, nil), ""
	if err := m.server.WaitGreeting(); err != nil {
		return err
	}
	if m.server.State() == imap.ConnStateAuthenticated {
		return nil
	}
	username, password := m.client.Values["username"], m.client.Values["password"]
	var err error
	if caps := m.server.Caps(); caps.Has(imap.CapLoginDisabled) && caps.Has(imap.AuthCap(sasl.Plain)) {
		err = m.server.Authenticate(sasl.NewPlainClient("", username, password))
	} else {
		err = m.server.Login(username, password).Wait()
	}
	return m.answer(err, 401)
}

// answer turns the server's refusal into an *Error with a status, unless the server
// says that it is a passing problem. Other errors are those of the connection.
func (m *imapMail) answer(err error, status int) error {
	var refused *imap.Error
	if !errors.As(err, &refused) || refused.Type != imap.StatusResponseTypeNo && refused.Type != imap.StatusResponseTypeBad {
		return err
	}
	switch refused.Code {
	case imap.ResponseCodeUnavailable, imap.ResponseCodeInUse, imap.ResponseCodeLimit, imap.ResponseCodeServerBug:
		status = 503
	}
	return m.refusal(status, refused.Text)
}

func (m *imapMail) examine(folder string) error {
	if m.folder == folder {
		return nil
	}
	m.folder = ""
	opened, err := m.server.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return m.answer(err, 404)
	}
	m.folder, m.validity = folder, opened.UIDValidity
	return nil
}

// skipped are the usual names of such folders, for servers that do not mark them.
var skipped = []string{"junk", "junk e-mail", "junk email", "spam", "bulk mail", "trash", "bin", "deleted items", "deleted messages", "drafts"}

// folders lists where mail is kept, without spam, deleted mail and drafts.
func (m *imapMail) folders(ctx context.Context) ([]string, error) {
	var list []*imap.ListData
	err := m.do(ctx, func() error {
		var options *imap.ListOptions
		if caps := m.server.Caps(); caps.Has(imap.CapSpecialUse) && caps.Has(imap.CapListExtended) {
			options = &imap.ListOptions{ReturnSpecialUse: true}
		}
		var err error
		list, err = m.server.List("", "*", options).Collect()
		return m.answer(err, 400)
	})
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, f := range list {
		has := func(attrs ...imap.MailboxAttr) bool {
			return slices.ContainsFunc(f.Attrs, func(a imap.MailboxAttr) bool {
				return slices.ContainsFunc(attrs, func(b imap.MailboxAttr) bool { return strings.EqualFold(string(a), string(b)) })
			})
		}
		name := f.Mailbox
		if f.Delim != 0 {
			name = name[strings.LastIndex(name, string(f.Delim))+1:]
		}
		switch {
		case has(imap.MailboxAttrNoSelect, imap.MailboxAttrNonExistent):
		case has(imap.MailboxAttrAll):
			// It holds the mail of all the others, as in Gmail.
			return []string{f.Mailbox}, nil
		case has(imap.MailboxAttrJunk, imap.MailboxAttrTrash, imap.MailboxAttrDrafts, imap.MailboxAttrFlagged), slices.Contains(skipped, strings.ToLower(name)):
		default:
			out = append(out, f.Mailbox)
		}
	}
	return out, nil
}

// messages lists the newest messages of a folder.
func (m *imapMail) messages(ctx context.Context, folder string, since time.Time) ([]imapMessage, error) {
	var uids []imap.UID
	var validity uint32
	err := m.do(ctx, func() error {
		if err := m.examine(folder); err != nil {
			return err
		}
		validity = m.validity
		found, err := m.server.UIDSearch(&imap.SearchCriteria{Since: since}, nil).Wait()
		if err != nil {
			return m.answer(err, 400)
		}
		uids = found.AllUIDs()
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(uids)
	uids = uids[max(0, len(uids)-maxFolder):]
	out := []imapMessage{}
	// Some servers accept only short commands.
	for part := range slices.Chunk(uids, 500) {
		if err := m.do(ctx, func() error {
			if err := m.examine(folder); err != nil {
				return err
			}
			found, err := m.server.Fetch(imap.UIDSetNum(part...), &imap.FetchOptions{UID: true, InternalDate: true}).Collect()
			for _, one := range found {
				if one.UID != 0 {
					out = append(out, imapMessage{folder, validity, one.UID, one.InternalDate})
				}
			}
			return m.answer(err, 400)
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (m *imapMail) read(ctx context.Context, from imapMessage, item *Item) error {
	var raw []byte
	err := m.do(ctx, func() error {
		if err := m.examine(from.folder); err != nil {
			return err
		}
		section := &imap.FetchItemBodySection{Peek: true, Partial: &imap.SectionPartial{Size: maxFile}}
		found, err := m.server.Fetch(imap.UIDSetNum(from.uid), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}}).Collect()
		if err != nil {
			return m.answer(err, 400)
		}
		for _, one := range found {
			if one.UID == from.uid && m.validity == from.validity && len(one.BodySection) > 0 {
				raw = one.BodySection[0].Bytes
				return nil
			}
		}
		return m.refusal(404, "this message was moved or deleted")
	})
	if err == nil {
		readMail(raw, item)
	}
	return err
}

func listIMAP(ctx context.Context, c *Client, emit func(Item) error) error {
	m := openIMAP(c)
	folders, err := m.folders(ctx)
	if err != nil {
		return err
	}
	all, since := []imapMessage{}, clock.Now().UTC().AddDate(-1, 0, 0)
	for _, folder := range folders {
		found, err := m.messages(ctx, folder, since)
		var refused *Error
		if errors.As(err, &refused) && refused.Status == 404 && !strings.EqualFold(folder, "INBOX") {
			continue // A shared folder may be listed and still not be the owner's to open.
		}
		if err != nil {
			return err
		}
		all = append(all, found...)
	}
	slices.SortStableFunc(all, func(a, b imapMessage) int {
		if order := b.at.Compare(a.at); order != 0 {
			return order
		}
		return int(int64(b.uid) - int64(a.uid))
	})
	for _, one := range all {
		// A message never changes, so its identifier is its version. The server
		// gives out other numbers under another validity.
		id := fmt.Sprintf("%s/%d/%d", one.folder, one.validity, one.uid)
		if err := emit(Item{ID: id, Version: id, At: one.at, Fetch: func(ctx context.Context, item *Item) error { return m.read(ctx, one, item) }}); err != nil {
			return err
		}
	}
	return nil
}

func whoamiIMAP(ctx context.Context, c *Client) (string, error) {
	defer c.Close()
	return mailAccount(c), openIMAP(c).do(ctx, func() error { return nil })
}
