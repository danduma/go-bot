package accounts

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func handler(h http.HandlerFunc) http.RoundTripper {
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h(w, r)
		res := w.Result()
		res.Request = r
		return res, nil
	})
}

// connect returns a client whose service answers from pages. A key is a method
// and an address, and matches the longest address that the request contains.
func connect(t *testing.T, id string, values map[string]string, pages map[string]string) *Client {
	t.Helper()
	service, ok := Find(id)
	if !ok {
		t.Fatal(id)
	}
	return &Client{Service: service, Values: values, Wait: func(context.Context, time.Duration) error { return nil },
		Token: func(context.Context, string) (string, error) { return "access", nil },
		Transport: handler(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			query, _ := url.QueryUnescape(r.URL.RawQuery)
			asked := r.Method + " " + r.URL.Host + r.URL.EscapedPath() + "?" + query + " " + string(body)
			best := ""
			for key := range pages {
				matched := true
				for i, part := range strings.Split(key, "|") {
					matched = matched && (i == 0 && strings.HasPrefix(asked, part) || i > 0 && strings.Contains(asked, part))
				}
				if matched && len(key) > len(best) {
					best = key
				}
			}
			if best == "" {
				t.Errorf("unexpected request: %s", asked)
				w.WriteHeader(404)
				return
			}
			if link, ok := strings.CutPrefix(pages[best], "next "); ok {
				number, rest, _ := strings.Cut(link, " ")
				w.Header().Set("X-Next-Page", number)
				_, _ = io.WriteString(w, rest)
				return
			}
			_, _ = io.WriteString(w, pages[best])
		})}
}

func collect(t *testing.T, c *Client, source string) []Item {
	t.Helper()
	for _, s := range c.Service.Sources {
		if s.ID != source {
			continue
		}
		items := []Item{}
		if err := s.List(t.Context(), c, func(item Item) error {
			if item.Fetch != nil {
				if err := item.Fetch(t.Context(), &item); err != nil {
					t.Fatal(err)
				}
			}
			items = append(items, item)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return items
	}
	t.Fatal("no source", source)
	return nil
}

func TestListings(t *testing.T) {
	mail := base64.URLEncoding.EncodeToString([]byte("Grüße, the budget is ready"))
	tests := []struct {
		service, source string
		values          map[string]string
		pages           map[string]string
		// want holds, for each item, texts that must appear in it.
		want [][]string
	}{
		{"spotify", "library", nil, map[string]string{
			"GET api.spotify.com/v1/me/tracks?": `{"items":[{"added_at":"2026-12-01T12:00:00Z","track":{"id":"one","name":"Fixture One","artists":[{"name":"Artist A"}],"album":{"name":"Album A"},"external_urls":{"spotify":"https://open.spotify.com/track/one"}}}],"next":null}`,
		}, [][]string{{"Fixture One", "Artist A", "Album A", "https://open.spotify.com/track/one", "2026-12-01"}}},
		{"spotify", "top", nil, map[string]string{
			"GET api.spotify.com/v1/me/top/tracks?": `{"items":[{"id":"one","name":"Fixture One","artists":[{"name":"Artist A"}],"album":{"name":"Album A"}}],"next":null}`,
		}, [][]string{{"Fixture One", "Artist A", "Album A"}}},
		{"google", "mail", nil, map[string]string{
			"GET gmail.googleapis.com/gmail/v1/users/me/messages?":               `{"messages":[{"id":"m1"}],"nextPageToken":"p2"}`,
			"GET gmail.googleapis.com/gmail/v1/users/me/messages?|pageToken=p2":  `{"messages":[{"id":"m2"}]}`,
			"GET gmail.googleapis.com/gmail/v1/users/me/messages/m1?format=full": `{"internalDate":"1767225600000","payload":{"mimeType":"multipart/mixed","headers":[{"name":"Subject","value":"Budget"},{"name":"from","value":"Ana <ana@example.com>"},{"name":"To","value":"me@example.com"}],"parts":[{"mimeType":"text/plain","body":{"data":"` + mail + `"}},{"mimeType":"application/pdf","filename":"plan.pdf","body":{}}]}}`,
			"GET gmail.googleapis.com/gmail/v1/users/me/messages/m2?format=full": `{"internalDate":"0","payload":{"mimeType":"text/html","headers":[],"body":{"data":"` + base64.RawURLEncoding.EncodeToString([]byte("<style>x{}</style><p>Only &amp; HTML</p>")) + `"}}}`,
		}, [][]string{{"Budget", "ana@example.com", "Grüße, the budget is ready", "plan.pdf", "#all/m1", "2026"}, {"Only & HTML"}}},
		{"google", "calendar", nil, map[string]string{
			"GET www.googleapis.com/calendar/v3/users/me/calendarList?":                       `{"items":[{"id":"me@example.com","summary":"Work"}]}`,
			"GET www.googleapis.com/calendar/v3/calendars/me@example.com/events?":             `{"items":[{"id":"e1","summary":"Review","updated":"v1","htmlLink":"https://cal/e1","location":"Room 4","description":"<b>Agenda</b>","start":{"dateTime":"2026-05-04T10:00:00+02:00"},"end":{"dateTime":"2026-05-04T11:00:00+02:00"},"attendees":[{"email":"bo@example.com","displayName":"Bo"}]}],"nextPageToken":"n"}`,
			"GET www.googleapis.com/calendar/v3/calendars/me@example.com/events?|pageToken=n": `{"items":[{"id":"e2","summary":"Holiday","start":{"date":"2026-06-01"},"end":{"date":"2026-06-02"}}]}`,
		}, [][]string{{"Review", "Room 4", "Bo <bo@example.com>", "Agenda", "Calendar: Work", "2026-05-04"}, {"Holiday", "2026-06-01"}}},
		{"google", "files", nil, map[string]string{
			"GET www.googleapis.com/drive/v3/files?":                                    `{"files":[{"id":"d1","name":"Plan","mimeType":"application/vnd.google-apps.document","modifiedTime":"2026-01-02T03:04:05Z","webViewLink":"https://docs/d1","owners":[{"displayName":"Ana"}]},{"id":"d2","name":"notes.txt","mimeType":"text/plain","size":"5"},{"id":"d3","name":"film.mp4","mimeType":"video/mp4","size":"5"}]}`,
			"GET www.googleapis.com/drive/v3/files/d1/export?mimeType=text/plain":       "The whole plan",
			"GET www.googleapis.com/drive/v3/files/d2?alt=media&supportsAllDrives=true": "Some notes",
		}, [][]string{{"Plan", "Ana", "The whole plan", "https://docs/d1"}, {"notes.txt", "Some notes"}, {"film.mp4"}}},
		{"microsoft", "mail", nil, map[string]string{
			"GET graph.microsoft.com/v1.0/me/mailFolders/junkemail":    `{"id":"junk"}`,
			"GET graph.microsoft.com/v1.0/me/mailFolders/deleteditems": `{"id":"bin"}`,
			"GET graph.microsoft.com/v1.0/me/messages?":                `{"value":[{"id":"a","changeKey":"k","subject":"Hello","from":{"emailAddress":{"name":"Ana","address":"ana@example.com"}},"receivedDateTime":"2026-01-02T03:04:05Z","parentFolderId":"in"},{"id":"b","parentFolderId":"junk"}],"@odata.nextLink":"https://graph.microsoft.com/v1.0/me/messages?$skip=1"}`,
			"GET graph.microsoft.com/v1.0/me/messages?$skip=1":         `{"value":[]}`,
			"GET graph.microsoft.com/v1.0/me/messages/a?":              `{"body":{"content":"Body text"},"toRecipients":[{"emailAddress":{"address":"me@example.com"}}]}`,
		}, [][]string{{"Hello", "Ana <ana@example.com>", "Body text", "me@example.com"}}},
		{"microsoft", "calendar", nil, map[string]string{
			"GET graph.microsoft.com/v1.0/me/calendarView?": `{"value":[{"id":"e","subject":"Standup","bodyPreview":"Daily","start":{"dateTime":"2026-01-02T09:00:00.0000000","timeZone":"UTC"},"end":{"dateTime":"2026-01-02T09:15:00.0000000"},"location":{"displayName":"Teams"}}]}`,
		}, [][]string{{"Standup", "Daily", "Teams", "2026-01-02"}}},
		{"microsoft", "files", nil, map[string]string{
			"GET graph.microsoft.com/v1.0/me/drive/root/delta?":     `{"value":[{"id":"r","name":"root"},{"id":"f","name":"todo.md","eTag":"1","size":4,"webUrl":"https://od/f","file":{},"parentReference":{"path":"/drive/root:/Work"},"lastModifiedBy":{"user":{"displayName":"Ana"}}},{"id":"g","name":"old.md","file":{},"deleted":{}}]}`,
			"GET graph.microsoft.com/v1.0/me/drive/items/f/content": "# Things",
		}, [][]string{{"todo.md", "Folder: /Work/", "# Things", "Ana"}}},
		{"dropbox", "files", nil, map[string]string{
			"POST api.dropboxapi.com/2/files/list_folder?":          `{"entries":[{".tag":"folder","id":"id:0","name":"Docs"},{".tag":"file","id":"id:1","name":"å.txt","rev":"9","path_display":"/Docs/å.txt","size":3,"server_modified":"2026-01-02T03:04:05Z"}],"cursor":"c","has_more":true}`,
			"POST api.dropboxapi.com/2/files/list_folder/continue?": `{"entries":[],"cursor":"d","has_more":false}`,
			"POST content.dropboxapi.com/2/files/download?":         "words",
		}, [][]string{{"å.txt", "Path: /Docs/å.txt", "words", "https://www.dropbox.com/home/Docs/%C3%A5.txt"}}},
		{"box", "files", nil, map[string]string{
			"GET api.box.com/2.0/folders/0/items?": `{"entries":[{"id":"7","type":"folder","name":"Legal"}]}`,
			"GET api.box.com/2.0/folders/7/items?": `{"entries":[{"id":"8","type":"file","name":"nda.txt","size":3,"etag":"1"}]}`,
			"GET api.box.com/2.0/files/8/content?": "Agreement",
		}, [][]string{{"nda.txt", "Folder: /Legal/", "Agreement"}}},
		{"github", "issues", nil, map[string]string{
			"GET api.github.com/issues?":                      `[{"number":3,"title":"Crash","body":"It stops","state":"open","comments":1,"html_url":"https://gh/3","updated_at":"2026-01-02T03:04:05Z","user":{"login":"ana"},"labels":[{"name":"bug"}],"repository":{"full_name":"o/r"},"pull_request":{}}]`,
			"GET api.github.com/repos/o/r/issues/3/comments?": `[{"body":"Same here","user":{"login":"bo"}}]`,
		}, [][]string{{"Crash", "Pull request o/r#3, open", "bug", "It stops", "bo: Same here"}}},
		{"github", "repositories", nil, map[string]string{
			"GET api.github.com/user/repos?":       `[{"full_name":"o/r","description":"Tool","html_url":"https://gh/o/r","pushed_at":"2026-01-02T03:04:05Z","owner":{"login":"o"}}]`,
			"GET api.github.com/repos/o/r/readme?": "# Read me",
		}, [][]string{{"o/r", "Tool", "# Read me"}}},
		{"gitlab", "work", map[string]string{"site": "git.example.com"}, map[string]string{
			"GET git.example.com/api/v4/issues?":                               `[]`,
			"GET git.example.com/api/v4/issues?|&page=1&|scope=assigned_to_me": `next 2 [{"id":1,"title":"One","state":"opened"}]`,
			"GET git.example.com/api/v4/issues?|&page=2&|scope=assigned_to_me": `[{"id":2,"title":"Two"}]`,
			"GET git.example.com/api/v4/merge_requests?":                       `[]`,
			"GET git.example.com/api/v4/projects?":                             `[{"id":5,"path_with_namespace":"g/p","description":"Site"}]`,
		}, [][]string{{"One", "opened"}, {"Two"}, {"g/p", "Site"}}},
		{"linear", "issues", nil, map[string]string{
			"POST api.linear.app/graphql?|issues(":                 `{"data":{"issues":{"nodes":[{"id":"1","identifier":"ENG-1","title":"Fix","description":"Details","state":{"name":"Todo"},"team":{"name":"Eng"},"assignee":null,"creator":{"name":"Ana"},"comments":{"nodes":[{"body":"Ok","user":{"name":"Bo"}}]}}],"pageInfo":{"hasNextPage":true,"endCursor":"x"}}}}`,
			"POST api.linear.app/graphql?|issues(|\"after\":\"x\"": `{"data":{"issues":{"nodes":[{"id":"2","identifier":"ENG-2","title":"Next"}],"pageInfo":{}}}}`,
		}, [][]string{{"ENG-1 Fix", "Todo", "Details", "Bo: Ok", "Ana"}, {"ENG-2 Next"}}},
		{"linear", "documents", nil, map[string]string{
			"POST api.linear.app/graphql?|projects(":  `{"data":{"projects":{"nodes":[{"id":"p","name":"Launch","content":"Goals"}],"pageInfo":{}}}}`,
			"POST api.linear.app/graphql?|documents(": `{"data":{"documents":{"nodes":[],"pageInfo":{}}}}`,
		}, [][]string{{"Launch", "Goals"}}},
		{"trello", "cards", map[string]string{"key": "K", "token": "T"}, map[string]string{
			"GET api.trello.com/1/members/me/boards?": `[{"id":"b","name":"Home"}]`,
			"GET api.trello.com/1/boards/b/lists?":    `[{"id":"l","name":"Doing"}]`,
			"GET api.trello.com/1/boards/b/cards?":    `[{"id":"c","name":"Paint","desc":"Blue","idList":"l","due":null,"url":"https://t/c","actions":[{"data":{"text":"Bought it"},"memberCreator":{"fullName":"Ana"}}]}]`,
		}, [][]string{{"Paint", "Blue", "Board: Home", "List: Doing", "Ana: Bought it"}}},
		{"notion", "pages", nil, map[string]string{
			"POST api.notion.com/v1/search?":                        `{"results":[{"object":"page","id":"p","url":"https://n/p","last_edited_time":"2026-01-02T03:04:05Z","properties":{"Name":{"type":"title","title":[{"plain_text":"Trip"}]},"Status":{"type":"status","status":{"name":"Booked"}},"Empty":{"type":"url","url":null}}}],"next_cursor":"z"}`,
			"POST api.notion.com/v1/search?|\"start_cursor\":\"z\"": `{"results":[{"object":"database","id":"d","title":[{"plain_text":"Trips"}]}],"next_cursor":null}`,
			"GET api.notion.com/v1/blocks/p/children?":              `{"results":[{"id":"b1","type":"toggle","has_children":true,"toggle":{"rich_text":[{"plain_text":"Packing"}]}},{"id":"s","type":"child_page","has_children":true,"child_page":{"title":"Sub"}}]}`,
			"GET api.notion.com/v1/blocks/b1/children?":             `{"results":[{"id":"b2","type":"to_do","to_do":{"rich_text":[{"plain_text":"Socks"}]}}]}`,
		}, [][]string{{"Trip", "Status: Booked", "Packing\n  Socks", "Sub"}, {"Trips"}}},
		{"atlassian", "issues", map[string]string{"site": "a.atlassian.net", "email": "e", "token": "t"}, map[string]string{
			"POST a.atlassian.net/rest/api/3/search/jql?": `{"issues":[{"key":"OPS-1","fields":{"summary":"Server down","updated":"2026-01-02T03:04:05.000+0100","status":{"name":"Open"},"project":{"name":"Ops"},"assignee":null,"description":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Reboot"}]}]},"comment":{"comments":[{"author":{"displayName":"Bo"},"body":{"type":"doc","content":[{"type":"text","text":"Done"}]}}]}}}]}`,
		}, [][]string{{"OPS-1 Server down", "Open", "Reboot", "Bo: Done", "2026-01-02", "https://a.atlassian.net/browse/OPS-1"}}},
		{"atlassian", "pages", map[string]string{"site": "a.atlassian.net"}, map[string]string{
			"GET a.atlassian.net/wiki/api/v2/pages?":         `{"results":[{"id":"1","title":"Handbook","version":{"number":2},"_links":{"webui":"/spaces/X/1"}}],"_links":{"next":"/wiki/api/v2/pages?cursor=c"}}`,
			"GET a.atlassian.net/wiki/api/v2/pages?cursor=c": `{"results":[]}`,
			"GET a.atlassian.net/wiki/api/v2/pages/1?":       `{"body":{"storage":{"value":"<p>Rules</p>"}}}`,
		}, [][]string{{"Handbook", "Rules", "https://a.atlassian.net/wiki/spaces/X/1"}}},
		{"asana", "tasks", nil, map[string]string{
			"GET app.asana.com/api/1.0/users/me?":       `{"data":{"workspaces":[{"gid":"w","name":"Acme"}]}}`,
			"GET app.asana.com/api/1.0/tasks?":          `{"data":[{"gid":"1","name":"Call","notes":"Today","due_on":"2026-01-02","projects":[{"name":"Sales"}]}],"next_page":{"offset":"o"}}`,
			"GET app.asana.com/api/1.0/tasks?|offset=o": `{"data":[],"next_page":null}`,
		}, [][]string{{"Call", "Today", "Sales", "Acme"}}},
		{"todoist", "tasks", nil, map[string]string{
			"GET api.todoist.com/api/v1/projects?": `{"results":[{"id":"p","name":"Errands"}],"next_cursor":null}`,
			"GET api.todoist.com/api/v1/tasks?":    `{"results":[{"id":"t","content":"Milk","project_id":"p","due":{"date":"2026-01-02","string":"tomorrow"}}],"next_cursor":null}`,
		}, [][]string{{"Milk", "Errands", "2026-01-02"}}},
		{"clickup", "tasks", nil, map[string]string{
			"GET api.clickup.com/api/v2/team?":        `{"teams":[{"id":"1","name":"Acme"}]}`,
			"GET api.clickup.com/api/v2/team/1/task?": `{"tasks":[{"id":"x","name":"Ship","text_content":"Box","date_updated":"1767225600000","status":{"status":"open"},"list":{"name":"Out"}}],"last_page":true}`,
		}, [][]string{{"Ship", "Box", "open", "Out"}}},
		{"airtable", "records", nil, map[string]string{
			"GET api.airtable.com/v0/meta/bases?":          `{"bases":[{"id":"b","name":"CRM"}]}`,
			"GET api.airtable.com/v0/meta/bases/b/tables?": `{"tables":[{"id":"t","name":"People","primaryFieldId":"f1","fields":[{"id":"f1","name":"Name"},{"id":"f2","name":"Age"}]}]}`,
			"GET api.airtable.com/v0/b/t?":                 `{"records":[{"id":"r","fields":{"f1":"Ana","f2":40}}]}`,
		}, [][]string{{"Ana", "Base: CRM", "Age: 40"}}},
		{"hubspot", "records", nil, map[string]string{
			"GET api.hubapi.com/crm/v3/objects/contacts?":         `{"results":[{"id":"1","properties":{"firstname":"Ana","lastname":"Ray","email":null}}],"paging":{"next":{"after":"9"}}}`,
			"GET api.hubapi.com/crm/v3/objects/contacts?after=9&": `{"results":[]}`,
			"GET api.hubapi.com/crm/v3/objects/companies?":        `{"results":[]}`,
			"GET api.hubapi.com/crm/v3/objects/deals?":            `{"results":[{"id":"2","properties":{"dealname":"Big","amount":"10"}}]}`,
		}, [][]string{{"Ana Ray"}, {"Big", "amount: 10"}}},
	}
	covered := map[string]bool{}
	for _, test := range tests {
		covered[test.service+"/"+test.source] = true
		t.Run(test.service+"/"+test.source, func(t *testing.T) {
			items := collect(t, connect(t, test.service, test.values, test.pages), test.source)
			if len(items) != len(test.want) {
				t.Fatalf("got %d items: %+v", len(items), items)
			}
			for i, want := range test.want {
				item := items[i]
				all := strings.Join([]string{item.Title, item.Author, item.URL, item.Text, item.At.String()}, "\n")
				for _, text := range want {
					if !strings.Contains(all, text) {
						t.Errorf("item %d lacks %q:\n%s", i, text, all)
					}
				}
			}
		})
	}
	for _, s := range Catalog {
		for _, source := range s.Sources {
			// Mail servers do not speak HTTP; mail_test.go covers them.
			if !covered[s.ID+"/"+source.ID] && s.ID != "imap" && s.ID != "pop3" {
				t.Errorf("%s/%s has no test", s.ID, source.ID)
			}
		}
	}
}

func TestCalendarEntriesKnowTheirEnd(t *testing.T) {
	google := connect(t, "google", nil, map[string]string{
		"GET www.googleapis.com/calendar/v3/users/me/calendarList?": `{"items":[{"id":"me","summary":"Work","accessRole":"owner"},{"id":"holidays","summary":"Holidays","accessRole":"reader"}]}`,
		"GET www.googleapis.com/calendar/v3/calendars/me/events?": `{"items":[
			{"id":"timed","start":{"dateTime":"2026-05-04T10:00:00+02:00"},"end":{"dateTime":"2026-05-04T11:00:00+02:00"},"attendees":[{"email":"bo@example.com","responseStatus":"declined"},{"email":"me@example.com","self":true,"responseStatus":"accepted"}]},
			{"id":"days","start":{"date":"2026-06-01"},"end":{"date":"2026-06-03"}},
			{"id":"birthday","transparency":"transparent","start":{"date":"2026-06-01"},"end":{"date":"2026-06-02"}},
			{"id":"declined","start":{"dateTime":"2026-05-04T10:00:00Z"},"end":{"dateTime":"2026-05-04T11:00:00Z"},"attendees":[{"email":"me@example.com","self":true,"responseStatus":"declined"}]}]}`,
		"GET www.googleapis.com/calendar/v3/calendars/holidays/events?": `{"items":[{"id":"may","start":{"date":"2026-05-01"},"end":{"date":"2026-05-02"}}]}`,
	})
	microsoft := connect(t, "microsoft", nil, map[string]string{
		"GET graph.microsoft.com/v1.0/me/calendarView?": `{"value":[
			{"id":"timed","showAs":"busy","start":{"dateTime":"2026-01-02T09:00:00.0000000","timeZone":"UTC"},"end":{"dateTime":"2026-01-02T09:15:00.0000000","timeZone":"UTC"}},
			{"id":"days","isAllDay":true,"showAs":"oof","start":{"dateTime":"2026-06-01T00:00:00.0000000"},"end":{"dateTime":"2026-06-03T00:00:00.0000000"}},
			{"id":"free","showAs":"free","start":{"dateTime":"2026-01-02T09:00:00.0000000"},"end":{"dateTime":"2026-01-02T10:00:00.0000000"}},
			{"id":"cancelled","isCancelled":true,"showAs":"busy","start":{"dateTime":"2026-01-02T09:00:00.0000000"},"end":{"dateTime":"2026-01-02T10:00:00.0000000"}},
			{"id":"declined","showAs":"busy","responseStatus":{"response":"declined"},"start":{"dateTime":"2026-01-02T09:00:00.0000000"},"end":{"dateTime":"2026-01-02T10:00:00.0000000"}}]}`,
	})
	for _, test := range []struct {
		client *Client
		want   []string
	}{
		{google, []string{
			"me/timed 2026-05-04T08:00:00Z 2026-05-04T09:00:00Z false false",
			"me/days 2026-06-01T00:00:00Z 2026-06-03T00:00:00Z true false",
			"me/birthday 2026-06-01T00:00:00Z 2026-06-02T00:00:00Z true true",
			"me/declined 2026-05-04T10:00:00Z 2026-05-04T11:00:00Z false true",
			"holidays/may 2026-05-01T00:00:00Z 2026-05-02T00:00:00Z true false",
		}},
		{microsoft, []string{
			"timed 2026-01-02T09:00:00Z 2026-01-02T09:15:00Z false false",
			"days 2026-06-01T00:00:00Z 2026-06-03T00:00:00Z true false",
			"free 2026-01-02T09:00:00Z 2026-01-02T10:00:00Z false true",
			"cancelled 2026-01-02T09:00:00Z 2026-01-02T10:00:00Z false true",
			"declined 2026-01-02T09:00:00Z 2026-01-02T10:00:00Z false true",
		}},
	} {
		got := []string{}
		for _, item := range collect(t, test.client, "calendar") {
			got = append(got, fmt.Sprint(item.ID, " ", item.At.UTC().Format(time.RFC3339), " ", item.Ends.UTC().Format(time.RFC3339), " ", item.WholeDay, " ", item.Free))
		}
		if strings.Join(got, "\n") != strings.Join(test.want, "\n") {
			t.Errorf("%s:\n%s", test.client.Service.ID, strings.Join(got, "\n"))
		}
	}
}

func TestCatalogIsComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range Catalog {
		if seen[s.ID] || s.Name == "" || s.Category == "" || s.About == "" || s.Whoami == nil || len(s.Fields) == 0 || len(s.Steps) == 0 {
			t.Errorf("%s is incomplete or repeated", s.ID)
		}
		seen[s.ID] = true
		// Mail servers of any provider have no web API and no single help page.
		if !s.ReadOnly && (s.Guide == "" || len(s.Hosts) == 0 || !strings.HasPrefix(s.Help, "https://")) {
			t.Errorf("%s has no complete web API", s.ID)
		}
		if s.MCP != "" && !strings.HasPrefix(s.MCP, "https://") {
			t.Error(s.ID, s.MCP)
		}
	}
}

func TestCredentialsStayWithTheirService(t *testing.T) {
	var asked []*http.Request
	c := connect(t, "figma", map[string]string{"token": "secret"}, nil)
	c.Transport = handler(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r)
		if r.URL.Host == "api.figma.com" {
			http.Redirect(w, r, "https://storage.example.com/file", 302)
		}
	})
	if _, err := c.Do(t.Context(), Request{Method: "GET", URL: "https://api.figma.com/v1/x"}); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || asked[0].Header.Get("X-Figma-Token") != "secret" || asked[1].Header.Get("X-Figma-Token") != "" {
		t.Fatal("the redirect target received the token, or the service did not")
	}
	for _, address := range []string{"https://evil.example.com/", "http://api.figma.com/v1/me", "https://api.figma.com:8443/", "https://api.figma.com@evil.example.com/", "https://api.figma.com.evil.example.com/"} {
		if _, err := c.Do(t.Context(), Request{Method: "GET", URL: address}); !errors.Is(err, ErrHost) {
			t.Error(address, err)
		}
	}
	if len(asked) != 2 {
		t.Error("a request left for a foreign address")
	}
}

func TestRefusedTokenIsRenewedOnce(t *testing.T) {
	c := connect(t, "google", nil, nil)
	tokens, calls := []string{}, 0
	c.Token = func(_ context.Context, refused string) (string, error) {
		tokens = append(tokens, refused)
		return fmt.Sprintf("t%d", len(tokens)), nil
	}
	c.Transport = handler(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer t2" {
			w.WriteHeader(401)
		}
	})
	out, err := c.Do(t.Context(), Request{Method: "GET", URL: gmailAPI})
	if err != nil || out.Status != 200 || calls != 2 || tokens[1] != "t1" {
		t.Fatal(out.Status, err, calls, tokens)
	}
	c.Transport = handler(func(w http.ResponseWriter, _ *http.Request) { calls++; w.WriteHeader(401) })
	calls = 0
	if out, err := c.Do(t.Context(), Request{Method: "GET", URL: gmailAPI}); err != nil || out.Status != 401 || calls != 2 {
		t.Fatal("a refused account was asked again and again", out.Status, err, calls)
	}
}

func TestListingWaitsWhenAskedTo(t *testing.T) {
	c := connect(t, "todoist", map[string]string{"token": "x"}, nil)
	waits := []time.Duration{}
	c.Wait = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	c.Transport = handler(func(w http.ResponseWriter, _ *http.Request) {
		if len(waits) < 2 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(429)
			return
		}
		_, _ = io.WriteString(w, `{"email":"me@example.com"}`)
	})
	if name, err := c.Service.Whoami(t.Context(), c); err != nil || name != "me@example.com" || len(waits) != 2 || waits[0] != 7*time.Second {
		t.Fatal(name, err, waits)
	}
	c.Transport = handler(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(403)
		_, _ = io.WriteString(w, `{"error":{"message":"Turn on the API"}}`)
	})
	if _, err := c.Service.Whoami(t.Context(), c); err == nil || !strings.Contains(err.Error(), "Turn on the API") {
		t.Fatal("the reason was lost", err)
	}
}

func TestReadsOnly(t *testing.T) {
	query := func(text string) []byte { b, _ := json.Marshal(map[string]string{"query": text}); return b }
	for _, test := range []struct {
		service, method, url string
		body                 []byte
		want                 bool
	}{
		{"google", "GET", gmailAPI + "messages", nil, true},
		{"google", "POST", gmailAPI + "messages/send", nil, false},
		{"google", "GET", gmailAPI + "messages?$httpMethod=DELETE", nil, false},
		{"google", "DELETE", gmailAPI + "messages/1", nil, false},
		{"linear", "POST", linearAPI, query("{viewer{id}}"), true},
		{"linear", "POST", linearAPI, query("query A{viewer{id}} mutation B{issueDelete(id:1){success}}"), false},
		{"linear", "POST", linearAPI, []byte(`{"query":"\u006dutation{x}"}`), false},
		{"linear", "POST", linearAPI, []byte(`[{"query":"mutation{x}"}]`), false},
		{"linear", "POST", linearAPI, nil, false},
		{"linear", "POST", linearAPI, []byte(`{"query":"mutation{x}","Query":"{viewer{id}}"}`), false},
		{"linear", "POST", linearAPI, []byte(`{"query":"{viewer{id}}","query":"mutation{x}"}`), false},
		{"linear", "POST", linearAPI, []byte(`{"QUERY":"{viewer{id}}"}`), false},
		{"linear", "POST", linearAPI, []byte(`{"variables":{"query":"a"},"query":"{viewer{id}}"}`), true},
		{"linear", "POST", linearAPI + "?query=mutation%7Bx%7D", query("{viewer{id}}"), false},
		{"slack", "GET", "https://slack.com/api/search.messages", nil, true},
		{"slack", "GET", "https://slack.com/api/conversations.history", nil, true},
		{"slack", "GET", "https://slack.com/api/chat.postMessage", nil, false},
		{"slack", "GET", "https://slack.com/api/conversations.archive", nil, false},
		{"dropbox", "POST", "https://api.dropboxapi.com/2/files/search_v2", nil, true},
		{"dropbox", "POST", "https://api.dropboxapi.com/2/files/delete_v2", nil, false},
		{"notion", "POST", "https://api.notion.com/v1/databases/abc/query", nil, true},
		{"notion", "POST", "https://api.notion.com/v1/pages", nil, false},
		{"github", "PUT", "https://api.github.com/x", nil, false},
	} {
		service, _ := Find(test.service)
		if got := service.ReadsOnly(Request{Method: test.method, URL: test.url, Body: test.body}); got != test.want {
			t.Errorf("%s %s %s: %t", test.method, test.url, test.body, got)
		}
	}
}

func archive(files map[string]string) []byte {
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for name, text := range files {
		f, _ := w.Create(name)
		_, _ = io.WriteString(f, text)
	}
	_ = w.Close()
	return out.Bytes()
}

func TestFileText(t *testing.T) {
	for _, test := range []struct {
		name string
		data []byte
		want []string
		not  string
	}{
		{"a.docx", archive(map[string]string{"word/document.xml": `<w:document xmlns:w="w"><w:p><w:r><w:t>First</w:t></w:r><w:r><w:t xml:space="preserve"> line</w:t></w:r></w:p><w:p><w:r><w:t>Second &amp; last</w:t></w:r></w:p></w:document>`}), []string{"First line\nSecond & last"}, ""},
		{"a.xlsx", archive(map[string]string{"xl/sharedStrings.xml": `<sst><si><t>Name</t></si></sst>`, "xl/worksheets/sheet1.xml": `<worksheet><row><c t="s"><v>0</v></c><c><f>SUM(A1)</f><v>42</v></c></row></worksheet>`}), []string{"Name", "42"}, "SUM"},
		{"a.pptx", archive(map[string]string{"ppt/slides/slide2.xml": `<s><p><t>Two</t></p></s>`, "ppt/slides/slide10.xml": `<s><p><t>Ten</t></p></s>`}), []string{"Two\n\nTen"}, ""},
		{"a.html", []byte("<head><title>x</title></head><p>One<p>Two"), []string{"One\nTwo"}, "x"},
		{"a.txt", []byte("plain"), []string{"plain"}, ""},
		{"a.docx", []byte("not a document"), nil, "not"},
		{"a.exe", []byte("MZ"), nil, "MZ"},
		{"a.txt", []byte{0, 1, 2}, nil, "\x01"},
	} {
		got := FileText(t.Context(), test.name, test.data)
		for _, want := range test.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q lacks %q", test.name, got, want)
			}
		}
		if test.not != "" && strings.Contains(got, test.not) {
			t.Errorf("%s: %q", test.name, got)
		}
	}
}

func TestForbiddenRateLimits(t *testing.T) {
	c := connect(t, "github", map[string]string{"token": "x"}, nil)
	waits := []time.Duration{}
	c.Wait = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	reset := time.Minute
	c.Transport = handler(func(w http.ResponseWriter, _ *http.Request) {
		if len(waits) > 0 {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(reset).Unix(), 10))
		w.WriteHeader(403)
		_, _ = io.WriteString(w, `{"message":"API rate limit exceeded"}`)
	})
	in := Request{Method: "GET", URL: "https://api.github.com/user"}
	if out, err := c.raw(t.Context(), in); err != nil || out.Status != 200 || len(waits) != 1 || waits[0] < 50*time.Second || waits[0] > time.Minute {
		t.Fatal(out.Status, err, waits)
	}
	// A long limit is reported as a limit at once, not as a missing permission.
	waits, reset = nil, time.Hour
	if out, err := c.raw(t.Context(), in); len(waits) != 0 || out.Status != 429 {
		t.Fatal(out.Status, err, waits)
	}
}

// Google counts requests by the minute and does not say when to come back.
func TestListingWaitsForTheNextMinute(t *testing.T) {
	c := connect(t, "google", nil, nil)
	waited := time.Duration(0)
	c.Wait = func(_ context.Context, d time.Duration) error { waited += d; return nil }
	c.Transport = handler(func(w http.ResponseWriter, _ *http.Request) {
		if waited < time.Minute {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"error":{"message":"Quota exceeded","errors":[{"reason":"rateLimitExceeded"}]}}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	})
	in := Request{Method: "GET", URL: gmailAPI + "messages"}
	if out, err := c.raw(t.Context(), in); err != nil || out.Status != 200 {
		t.Fatal(out.Status, err, waited)
	}
	// A service that is broken gets no more attempts than before.
	waited = 0
	c.Transport = handler(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) })
	if out, err := c.raw(t.Context(), in); err == nil || out.Status != 500 || waited != 15*time.Second {
		t.Fatal(out.Status, err, waited)
	}
}
