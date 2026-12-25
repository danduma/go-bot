# Connections

Connections give Kami access to your accounts on other services. Add them under
**Settings → Connections**. Kami keeps a searchable copy of what you choose, and
can use the service's API within the access you set.

## Services

| Service | Connect with | Kept searchable |
| --- | --- | --- |
| Google | Your own OAuth app | Gmail, Calendar, Drive (with the text of Docs, Sheets and Slides) |
| Microsoft 365 | Your own Entra app | Outlook mail, Outlook calendar, OneDrive |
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

## Access

| Setting | Effect |
| --- | --- |
| Only read (default) | Requests that would change something are refused |
| Ask me before each change | Kami shows you the exact request and makes the change only after you press **Allow once** |
| Make changes without asking | Kami sends changes directly |

A new connection can only read. Google and Microsoft then get a sign-in that
cannot change anything, whatever Kami tries; choosing another setting needs a new
sign-in.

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
what is not in the copy.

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
`connected_api`. The HTTP interface is in
[the API reference](api.md#channels-and-connections).
