package accounts

import (
	"encoding/json"
	"net/url"
	"path"
	"testing"
)

func TestReversible(t *testing.T) {
	query := func(text string) string {
		b, _ := json.Marshal(map[string]string{"query": text})
		return string(b)
	}
	const (
		calendar   = "https://www.googleapis.com/calendar/v3/calendars/me%40example.com/events"
		drive      = "https://www.googleapis.com/drive/v3/files"
		driveMedia = "https://www.googleapis.com/upload/drive/v3/files"
		sheet      = "https://sheets.googleapis.com/v4/spreadsheets/s"
		outlook    = "https://graph.microsoft.com/v1.0/me/"
		dropbox    = "https://api.dropboxapi.com/2/files/"
		box        = "https://api.box.com/2.0/"
		github     = "https://api.github.com/repos/o/r/"
		gitlab     = "https://gitlab.com/api/v4/projects/group%2Fproject/"
		trello     = "https://api.trello.com/1/"
		notion     = "https://api.notion.com/v1/"
		site       = "https://example.atlassian.net"
		asana      = "https://app.asana.com/api/1.0/"
		todoist    = "https://api.todoist.com/api/v1/"
		clickup    = "https://api.clickup.com/api/v2/"
		airtable   = "https://api.airtable.com/v0/"
		hubspot    = "https://api.hubapi.com/crm/v3/objects/"
		monday     = "https://api.monday.com/v2"
		sentry     = "https://sentry.io/api/0/"
		intercom   = "https://api.intercom.io/"
	)
	for _, test := range []struct {
		service, method, url, body string
		want                       bool
	}{
		// Labels and archiving, but not the way to the bin.
		{"google", "POST", gmailAPI + "messages/1/modify", `{"addLabelIds":["Label_1"],"removeLabelIds":["INBOX"]}`, true},
		{"google", "POST", gmailAPI + "messages/batchModify", `{"ids":["1"],"addLabelIds":["STARRED"]}`, true},
		{"google", "POST", gmailAPI + "threads/1/modify", `{"addLabelIds":["TRASH"]}`, false},
		{"google", "POST", gmailAPI + "messages/1/modify", `{"addLabelIds":["SPAM"]}`, false},
		{"google", "POST", gmailAPI + "messages/1/modify", `{"add_label_ids":["TRASH"]}`, false},
		{"google", "POST", gmailAPI + "messages/1/modify", `not JSON`, false},
		{"google", "POST", gmailAPI + "messages/1/trash", "", false},
		{"google", "POST", gmailAPI + "messages/1/untrash", "", true},
		{"google", "DELETE", gmailAPI + "messages/1", "", false},
		{"google", "POST", gmailAPI + "messages/batchDelete", `{"ids":["1"]}`, false},
		// Writing a draft, but not sending it.
		{"google", "POST", gmailAPI + "drafts", `{"message":{"raw":"eA"}}`, true},
		{"google", "PUT", gmailAPI + "drafts/1", `{"message":{"raw":"eA"}}`, true},
		{"google", "POST", gmailAPI + "drafts/send", `{"id":"1"}`, false},
		{"google", "POST", gmailAPI + "messages/send", `{"raw":"eA"}`, false},
		{"google", "POST", gmailAPI + "drafts?$httpMethod=DELETE", `{}`, false},

		// A calendar change, unless it involves or tells guests.
		{"google", "POST", calendar, `{"summary":"Dentist","start":{},"end":{}}`, true},
		{"google", "POST", calendar + "?sendUpdates=none", `{"summary":"Dentist"}`, true},
		{"google", "POST", calendar, `{"summary":"Lunch","attendees":[{"email":"bo@example.com"}]}`, false},
		{"google", "PATCH", calendar + "/e", `{"start":{},"end":{}}`, true},
		{"google", "PATCH", calendar + "/e?sendUpdates=all", `{"start":{},"end":{}}`, false},
		{"google", "PATCH", calendar + "/e?sendUpdates=externalOnly", `{"start":{}}`, false},
		{"google", "PATCH", calendar + "/e?sendNotifications=true", `{"start":{}}`, false},
		{"google", "PATCH", calendar + "/e", `{"status":"cancelled"}`, false},
		{"google", "PUT", calendar + "/e", `{"summary":"Dentist"}`, false},
		{"google", "DELETE", calendar + "/e", "", false},

		{"google", "POST", drive, `{"name":"Plan","parents":["f"]}`, true},
		{"google", "PATCH", drive + "/d?fields=id", `{"name":"Plan B"}`, true},
		{"google", "PATCH", drive + "/d", `{"trashed":true}`, false},
		{"google", "PATCH", drive + "/d?addParents=shared", `{}`, false},
		{"google", "PATCH", driveMedia + "/d?uploadType=media", "\x00 any file", true},
		{"google", "PATCH", driveMedia + "/d?uploadType=media&addParents=shared", "text", false},
		{"google", "PATCH", driveMedia + "/d?uploadType=multipart", `{"trashed":true}`, false},
		{"google", "POST", drive + "/d/permissions", `{"type":"anyone","role":"reader"}`, false},
		{"google", "POST", drive + "/d/comments", `{"content":"Hi"}`, false},
		{"google", "POST", "https://docs.googleapis.com/v1/documents/d:batchUpdate", `{"requests":[]}`, true},
		{"google", "POST", "https://slides.googleapis.com/v1/presentations/p:batchUpdate", `{"requests":[]}`, true},
		{"google", "POST", sheet + ":batchUpdate", `{"requests":[]}`, true},
		{"google", "PUT", sheet + "/values/Sheet1!A1:B2?valueInputOption=RAW", `{"values":[[1]]}`, true},
		{"google", "POST", sheet + "/values/A1:append?valueInputOption=RAW", `{"values":[[1]]}`, true},

		{"microsoft", "PATCH", outlook + "messages/1", `{"categories":["Bills"],"isRead":true}`, true},
		{"microsoft", "POST", outlook + "messages", `{"subject":"Draft"}`, true},
		{"microsoft", "POST", outlook + "messages/1/createReply", "", true},
		{"microsoft", "POST", outlook + "messages/1/reply", `{"comment":"Hi"}`, false},
		{"microsoft", "POST", outlook + "messages/1/send", "", false},
		{"microsoft", "POST", outlook + "sendMail", `{}`, false},
		{"microsoft", "POST", outlook + "messages/1/move", `{"destinationId":"archive"}`, true},
		{"microsoft", "POST", outlook + "messages/1/move", `{"destinationId":"deleteditems"}`, false},
		{"microsoft", "POST", outlook + "messages/1/move", `{"destinationId":"AAMk"}`, false},
		{"microsoft", "POST", outlook + "events", `{"subject":"Dentist","start":{},"end":{}}`, true},
		{"microsoft", "POST", outlook + "events", `{"subject":"Lunch","attendees":[{}]}`, false},
		// Outlook writes to an event's guests by itself, and the request does
		// not show whether it has any.
		{"microsoft", "PATCH", outlook + "events/1", `{"start":{}}`, false},
		{"microsoft", "PATCH", outlook + "events/1", `{"categories":["Work"]}`, true},
		{"microsoft", "PUT", outlook + "drive/items/f/content", "text", true},
		{"microsoft", "PUT", outlook + "drive/root:/Work/My%20notes/a.md:/content", "text", true},
		{"microsoft", "PATCH", outlook + "drive/items/f", `{"name":"b.md"}`, true},
		{"microsoft", "PATCH", outlook + "drive/items/f", `{"parentReference":{"id":"shared"}}`, false},
		{"microsoft", "POST", outlook + "drive/items/f/invite", `{}`, false},
		{"microsoft", "POST", "https://graph.microsoft.com/v1.0/$batch", `{"requests":[]}`, false},

		{"dropbox", "POST", "https://content.dropboxapi.com/2/files/upload", "text", true},
		{"dropbox", "POST", dropbox + "create_folder_v2", `{"path":"/a"}`, true},
		{"dropbox", "POST", dropbox + "delete_v2", `{"path":"/a"}`, false},
		{"dropbox", "POST", dropbox + "permanently_delete", `{"path":"/a"}`, false},
		{"dropbox", "POST", "https://api.dropboxapi.com/2/sharing/create_shared_link_with_settings", `{}`, false},
		{"box", "PUT", box + "files/1", `{"name":"b"}`, true},
		{"box", "PUT", box + "files/1", `{"shared_link":{"access":"open"}}`, false},
		{"box", "DELETE", box + "files/1", "", false},

		{"github", "POST", github + "issues/1/labels", `{"labels":["bug"]}`, true},
		{"github", "DELETE", github + "issues/1/labels/bug", "", true},
		{"github", "DELETE", github + "labels/bug", "", false},
		{"github", "PATCH", github + "issues/1", `{"labels":["bug"],"title":"Better"}`, true},
		{"github", "PATCH", github + "issues/1", `{"assignees":["bo"]}`, false},
		{"github", "PATCH", github + "issues/1", `{"state":"closed"}`, false},
		{"github", "POST", github + "issues", `{"title":"New"}`, false},
		{"github", "POST", github + "issues/1/comments", `{"body":"Hi"}`, false},
		{"github", "PUT", github + "pulls/1/merge", `{}`, false},
		{"github", "PUT", github + "contents/a.md", `{}`, false},
		{"github", "POST", "https://api.github.com/graphql", query("mutation{addLabelsToLabelable(input:{}){clientMutationId}}"), true},
		{"github", "POST", "https://api.github.com/graphql", query("mutation{deleteRef(input:{}){clientMutationId}}"), false},
		{"gitlab", "PUT", gitlab + "issues/1", `{"add_labels":"bug"}`, true},
		{"gitlab", "PUT", gitlab + "issues/1?remove_labels=bug", "", true},
		{"gitlab", "PUT", gitlab + "issues/1?state_event=close", `{"add_labels":"bug"}`, false},
		{"gitlab", "PUT", gitlab + "merge_requests/1/merge", "", false},

		{"linear", "POST", linearAPI, query("mutation A($id:String!){issueArchive(id:$id){success}}"), true},
		{"linear", "POST", linearAPI, query("mutation{issueArchive(id:1,trash:true){success}}"), false},
		{"linear", "POST", linearAPI, query(`mutation{a:issueAddLabel(id:"}",labelId:"{"){success} b:issueRemoveLabel(id:1,labelId:2){success}}`), true},
		{"linear", "POST", linearAPI, query("mutation{issueArchive(id:1){success} issueDelete(id:2){success}}"), false},
		{"linear", "POST", linearAPI, query("mutation{issueArchive:issueDelete(id:2){success}}"), false},
		{"linear", "POST", linearAPI, query("mutation{issueArchive(id:1){success} ...{issueDelete(id:2){success}}}"), false},
		{"linear", "POST", linearAPI, query("mutation{issueArchive(id:1){success}} mutation B{issueDelete(id:2){success}}"), false},
		{"linear", "POST", linearAPI, query("mutation{commentCreate(input:{}){success}}"), false},
		{"linear", "POST", linearAPI, `[{"query":"mutation{issueArchive(id:1){success}}"}]`, false},
		{"monday", "POST", monday, query("mutation{archive_item(item_id:1){id}}"), true},
		{"monday", "POST", monday, query("mutation{delete_item(item_id:1){id}}"), false},

		{"trello", "PUT", trello + "cards/1?idList=done", "", true},
		{"trello", "PUT", trello + "cards/1", `{"closed":true}`, true},
		{"trello", "PUT", trello + "cards/1?idMembers=bo", "", false},
		{"trello", "DELETE", trello + "cards/1", "", false},
		{"trello", "POST", trello + "cards/1/actions/comments?text=Hi", "", false},

		{"notion", "PATCH", notion + "pages/p", `{"properties":{"Status":{"status":{"name":"Done"}}}}`, true},
		{"notion", "PATCH", notion + "pages/p", `{"properties":{"Owner":{"people":[{"id":"u"}]}}}`, false},
		{"notion", "PATCH", notion + "pages/p", `{"archived":true}`, false},
		{"notion", "PATCH", notion + "pages/p", `{"in_trash":true}`, false},
		{"notion", "PATCH", notion + "blocks/b/children", `{"children":[{"paragraph":{"rich_text":[{"text":{"content":"Hi"}}]}}]}`, true},
		{"notion", "PATCH", notion + "blocks/b/children", `{"children":[{"paragraph":{"rich_text":[{"mention":{"user":{"id":"u"}}}]}}]}`, false},
		{"notion", "DELETE", notion + "blocks/b", "", false},
		{"notion", "POST", notion + "comments", `{}`, false},

		// Jira writes to everyone who watches an issue unless told not to.
		{"atlassian", "PUT", site + "/rest/api/3/issue/K-1?notifyUsers=false", `{"update":{"labels":[{"add":"x"}]}}`, true},
		{"atlassian", "PUT", site + "/rest/api/3/issue/K-1", `{"update":{"labels":[{"add":"x"}]}}`, false},
		{"atlassian", "PUT", site + "/rest/api/3/issue/K-1?notifyUsers=false", `{"update":{"comment":[{"add":{}}]}}`, false},
		{"atlassian", "DELETE", site + "/rest/api/3/issue/K-1", "", false},
		{"atlassian", "POST", site + "/wiki/api/v2/pages", `{"title":"Plan","status":"draft"}`, true},
		{"atlassian", "POST", site + "/wiki/api/v2/pages", `{"title":"Plan"}`, false},
		{"atlassian", "PUT", site + "/wiki/api/v2/pages/1", `{"id":"1","status":"current","title":"Plan","body":{},"version":{"number":4}}`, true},
		// Version 1 is how a draft gets published.
		{"atlassian", "PUT", site + "/wiki/api/v2/pages/1", `{"id":"1","status":"current","title":"Plan","body":{},"version":{"number":1}}`, false},

		{"asana", "PUT", asana + "tasks/1?opt_fields=name", `{"data":{"completed":true}}`, true},
		{"asana", "PUT", asana + "tasks/1", `{"data":{"assignee":"bo@example.com"}}`, false},
		{"asana", "POST", asana + "tasks", `{"data":{"name":"Buy milk","assignee":"me","workspace":"1"}}`, true},
		{"asana", "POST", asana + "tasks", `{"data":{"name":"Buy milk","assignee":"2"}}`, false},
		{"asana", "POST", asana + "tasks/1/stories", `{"data":{"text":"Hi"}}`, false},
		{"todoist", "POST", todoist + "tasks", `{"content":"Buy milk","due_string":"tomorrow"}`, true},
		{"todoist", "POST", todoist + "tasks", `{"content":"Buy milk","assignee_id":"2"}`, false},
		{"todoist", "POST", todoist + "tasks/1", `{"priority":4}`, true},
		{"todoist", "POST", todoist + "tasks/quick", `{"text":"Buy milk +Bo"}`, false},
		{"todoist", "POST", todoist + "tasks/1/close", "", true},
		{"todoist", "DELETE", todoist + "tasks/1", "", false},
		{"clickup", "PUT", clickup + "task/1", `{"status":"done"}`, true},
		{"clickup", "PUT", clickup + "task/1", `{"assignees":{"add":[2]}}`, false},
		{"clickup", "POST", clickup + "list/1/task", `{"name":"Buy milk"}`, true},
		{"clickup", "POST", clickup + "list/1/task", `{"name":"Buy milk","notify_all":true}`, false},

		{"airtable", "PATCH", airtable + "app1/Tasks/rec1", `{"fields":{"Done":true}}`, true},
		{"airtable", "POST", airtable + "app1/Tasks/rec1/comments", `{"text":"Hi"}`, false},
		{"airtable", "DELETE", airtable + "app1/Tasks/rec1", "", false},
		{"hubspot", "PATCH", hubspot + "contacts/1", `{"properties":{"phone":"1"}}`, true},
		{"hubspot", "PATCH", hubspot + "contacts/1", `{"properties":{"hubspot_owner_id":"1"}}`, false},
		{"hubspot", "POST", hubspot + "contacts/batch/archive", `{}`, false},
		{"sentry", "PUT", sentry + "issues/1/", `{"status":"resolved"}`, true},
		{"sentry", "PUT", sentry + "issues/1/", `{"isPublic":true}`, false},
		{"intercom", "POST", intercom + "conversations/1/tags", `{"id":"t","admin_id":"a"}`, true},
		{"intercom", "POST", intercom + "conversations/1/reply", `{}`, false},

		// Services where nothing is listed.
		{"stripe", "POST", "https://api.stripe.com/v1/refunds", "charge=1", false},
		{"slack", "POST", "https://slack.com/api/chat.postMessage", `{}`, false},
		{"slack", "GET", "https://slack.com/api/chat.postMessage", "", false},
		{"calendly", "POST", "https://api.calendly.com/scheduled_events/1/cancellation", `{}`, false},
		{"figma", "POST", "https://api.figma.com/v1/files/1/comments", `{}`, false},
	} {
		service, found := Find(test.service)
		if !found {
			t.Fatal(test.service)
		}
		if got := service.Reversible(Request{Method: test.method, URL: test.url, Body: []byte(test.body)}); got != test.want {
			t.Errorf("%s %s %s: %t", test.method, test.url, test.body, got)
		}
	}
}

func TestReversibleOneDriveContentPaths(t *testing.T) {
	microsoft, _ := Find("microsoft")
	for _, test := range []struct {
		method, path string
		want         bool
	}{
		{"PUT", "/v1.0/me/drive/root:/a.md:/content", true},
		{"PUT", "/v1.0/me/drive/root:/Work/a.md:/content", true},
		{"PUT", "/v1.0/me/drive/root:/Work/Notes/a.md:/content", true},
		{"PUT", "/v1.0/me/drive/root:/Work/Notes/2026/a.md:/content", true},
		{"PUT", "/v1.0/me/drive/root:/Work/Notes/2026/December/25/a.md:/content", true},
		{"PUT", "/v1.0/me/drive/root:/Work/My%20Notes/2026/a%23b.md:/content", true},
		{"PUT", "/v1.0/me/drive/root:/Work/Notes/2026/a.md:/content?$select=id", true},
		{"DELETE", "/v1.0/me/drive/root:/Work/Notes/2026/a.md:/content", false},
		{"POST", "/v1.0/me/drive/root:/Work/Notes/2026/a.md:/content", false},
		{"PATCH", "/v1.0/me/drive/root:/Work/Notes/2026/a.md:/content", false},
		{"PUT", "/v1.0/me/drive/root:/Work/Notes/2026/a.md", false},
		{"PUT", "/v1.0/me/drive/root:/Work/Notes/2026/a.md:/createLink", false},
		{"PUT", "/v1.0/me/drive/root:/Work/Notes/2026/a.md:/content/extra", false},
		{"PUT", "/v1.0/me/drive/root:/Work/Notes/2026/a.md:/contentExtra", false},
		{"PUT", "/v1.0/me/drive/root/Work/Notes/2026/a.md:/content", false},
		{"PUT", "/v1.0/me/drive/items/Work/Notes/2026/a.md/content", false},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			in := Request{Method: test.method, URL: "https://graph.microsoft.com" + test.path, Body: []byte("text")}
			if got := microsoft.Reversible(in); got != test.want {
				t.Errorf("Reversible() = %t, want %t", got, test.want)
			}
		})
	}
}

// The agent's tool gives parameters apart from the address.
func TestReversibleReadsSeparateParameters(t *testing.T) {
	google, _ := Find("google")
	in := Request{Method: "PATCH", URL: "https://www.googleapis.com/calendar/v3/calendars/primary/events/e", Query: url.Values{"sendUpdates": {"none"}}, Body: []byte(`{"start":{}}`)}
	if !google.Reversible(in) {
		t.Error("a change that tells nobody has to ask")
	}
	in.Query.Set("sendUpdates", "all")
	if google.Reversible(in) {
		t.Error("a change that emails its guests goes ahead")
	}
}

// A mistyped pattern never matches, which would only show as needless questions.
func TestReversiblePatterns(t *testing.T) {
	for _, service := range Catalog {
		for _, change := range service.Undo {
			if _, err := path.Match(change.Path, ""); err != nil || change.Path[0] != '/' {
				t.Errorf("%s: %q: %v", service.ID, change.Path, err)
			}
			switch change.Method {
			case "POST", "PUT", "PATCH", "DELETE":
			default:
				t.Errorf("%s %s: method %q", service.ID, change.Path, change.Method)
			}
		}
	}
}
