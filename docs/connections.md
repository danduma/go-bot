# Connections

Connections give Kami access to your accounts on other services. Add them under
**Settings → Accounts → Connections**. Kami keeps a searchable copy of what you choose, and
can use the service's API within the access you set. IMAP and POP3 mail can only be
read.

## Services

| Service | Connect with | Kept searchable |
| --- | --- | --- |
| Google | Your own OAuth app | Gmail, Calendar, Drive (with the text of Docs, Sheets and Slides) |
| Microsoft 365 | Your own Entra app | Outlook mail, Outlook calendar, OneDrive |
| IMAP mail | Mail server, username and password | Mail of the last year, from all folders except spam, trash and drafts |
| POP3 mail | Mail server, username and password | Mail in the inbox |
| Dropbox, Box | Your own app | Files |
| GitHub | Token | Issues, pull requests, repositories |
| GitLab | Token or browser | Projects, issues, merge requests |
| Linear | Key or browser | Issues, projects, documents |
| Trello | Key and token, or browser | Cards |
| Notion | Integration secret or browser | Pages |
| Jira and Confluence | API token or browser | Issues, pages |
| Asana | Token | Tasks assigned to you |
| Todoist | Token or browser | Open tasks |
| ClickUp | Token or browser | Tasks |
| Airtable | Token or browser | Records |
| HubSpot | Token | Contacts, companies, deals |
| Slack search, Figma, Calendly | Token | No copy; Kami asks the service |
| Monday, Sentry, Stripe, Intercom | Token or browser | No copy; Kami asks the service |
| Any other service with an MCP server | Address, with a token or browser sign-in | No copy |

"Browser" uses the MCP server that the service itself runs. It needs no setup,
but Kami cannot keep a searchable copy that way. To let Kami take part in Slack
conversations, use [Channels](channels.md).

### Your own OAuth app

Google, Microsoft, Dropbox and Box only let registered apps in, so you register
one for yourself. The settings page lists the steps. Use this redirect address:

```text
http://localhost:47215/callback
```

The desktop and mobile apps receive the answer by themselves. In a browser on
another computer, the last page does not load; copy its address and paste it
into Kami.

A Google app whose publishing status is **Testing** loses its sign-in after
seven days. Sign in again, or change the status.

### Mail from other providers

For mail that is not at Google or Microsoft, choose **IMAP mail**. Use **POP3
mail** only if your provider has no IMAP, because POP3 shows only the inbox.

| Field | Enter |
| --- | --- |
| Mail server | The IMAP or POP3 server from your provider's help pages, such as `imap.example.com` |
| Port | 993 for IMAP or 995 for POP3, unless your provider says otherwise |
| Username | Often your full address |
| Password | Your mail password, or an app password if your provider uses two-step sign-in |

The connection is encrypted with TLS from the start, and the server needs a valid
certificate. STARTTLS is not supported. Kami only reads: with IMAP your mail stays
unread, and with POP3 it stays on the server. Kami cannot send, move or delete mail
through these connections.

Kami stores the password with its other credentials and sends it only to the mail
server you entered. Commands and other tools never get it.

Of a message larger than 20 MB, Kami reads the first 20 MB. Attachments are listed
by name.

## Access

| Setting | Effect |
| --- | --- |
| Only read (default) | Requests that would change something are refused. In a chat, Kami may show a card that asks you to allow changes; nothing changes unless you press its button |
| Ask before what can't be undone | Kami archives, labels or edits by itself. Before it sends, permanently deletes or does anything else that cannot be undone, it shows you the exact request and waits until you press **Allow once** |
| Make changes without asking | Kami sends changes directly |

A connection added in Settings can only read, unless you choose otherwise.
Google and Microsoft then get a sign-in that cannot change anything, whatever Kami
tries. One added from a **Connect** card in a chat also starts with a sign-in that
can only read. The first time Kami needs to change something there, a second card
asks you to allow changes, and Kami still asks before what can't be undone.

### Parts of an account

For Google and Microsoft 365 you tick what Kami may use: mail, calendar, files. Kami asks the
service only for those. A Connect card ticks what the task needs, and you can tick
more. Under **Settings → Connections** you can change this at any time:

- **Add a part**: tick it and press **Allow**. Kami keeps using the others until you have signed in.
- **Remove a part**: untick it. Kami stops using it at once and deletes its searchable
  copy. Google and Microsoft may still list the permission until you remove Kami in
  your account there, but Kami does not use it.
- To remove the last part, remove the connection.

If you leave out a part on the service's own page, or take it back there later,
the rest keeps working and Settings shows what is missing. Connections from before
this choice existed keep everything they had.

The same setting covers the tools of a service connected through the browser or
an MCP server. Kami treats every tool as a change unless the service marks it as
read-only.

Kami can send a request only to the service's own addresses, and it never shows
credentials to the model.

## The searchable copy

Kami lists mail and calendars every five minutes and every other source every 30
minutes, up to the newest 5,000 items of each, and reads the ones that changed.
If a few items cannot be read, the others are still updated and Kami tries those
again next time. Items that were deleted from the service are deleted here too.
It reads the text of web pages, Office and OpenDocument files, and PDFs when
`pdftotext` is installed on the Host. The copy is a SQLite full-text index in the
account's Host data. Removing the connection deletes it.

The agent gets three tools: `connected_search`, `connected_read` and
`connected_api`. The last one calls the service's own API, so Kami can also reach
what is not in the copy. IMAP and POP3 mail have only the copy.

## Skills from OpenClaw and Hermes

Most service integrations of OpenClaw and Hermes Agent are skills: a `SKILL.md`
file that explains how to use a command-line tool or an API with a key from an
environment variable. Kami loads the same format. Turn on **Share with
command-line tools** for a token connection, and commands in your own chats get
the variables that these skills expect, for example `GH_TOKEN`,
`NOTION_API_KEY`, `TRELLO_API_KEY` and `TRELLO_TOKEN`. Command-line tools that a
skill needs must be installed on the Host.

Commands can then use the token without asking, whatever the access setting
says. Channels and other people never get it. The variables are set when a chat
starts, so open a new chat after changing this switch.

## For developers

`thirdparty/accounts` holds the service catalogue, sign-in, HTTP client, listing
and text extraction. `internal/connectors` holds storage, token renewal, the
index, the tools and approvals. To add a service, add an entry to the catalogue
in `thirdparty/accounts/catalog.go`; a service without a lister still gets
`connected_api`. IMAP and POP3 are in `mail.go`, `imap.go` and `pop3.go` there;
`internal/testsupport/mailserver` runs local servers for their tests. The HTTP interface is in
[the API reference](api.md#channels-and-connections).
