package accounts

import (
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Change is a kind of request whose effect the owner can take back: it labels,
// archives, writes a draft, adds something private, sets a simple value, or edits
// what keeps its earlier version. Sending, inviting, sharing, publishing, paying
// and deleting are never listed, and neither is moving something to the bin,
// because services empty it by themselves.
type Change struct {
	Method string
	// Path is a pattern for the address as it is sent, so * also covers an
	// identifier with an encoded slash.
	Path string
	// If decides by the request itself, where method and path are not enough.
	If func(edit) bool
}

// edit is what a request says beyond its method and path.
type edit struct {
	query url.Values
	body  []byte
}

// fields returns the members of a JSON body. No body has none.
func (e edit) fields() (map[string]any, bool) {
	fields := map[string]any{}
	if len(e.body) == 0 {
		return fields, true
	}
	err := json.Unmarshal(e.body, &fields)
	return fields, err == nil
}

// Reversible reports whether a change can go ahead without the owner's approval in
// a connection that allows changes. It answers no for everything the catalogue
// does not list, so ask ReadsOnly first.
func (s Service) Reversible(in Request) bool {
	u, query, ok := in.target()
	return ok && slices.ContainsFunc(s.Undo, func(c Change) bool {
		if c.Method != in.Method {
			return false
		}
		matched, _ := path.Match(c.Path, u.EscapedPath())
		// OneDrive's path-addressed content endpoint permits any folder depth;
		// path.Match's * stops at the first slash.
		if c.Path == "/v1.0/me/drive/root:/*:/content" {
			matched = strings.HasPrefix(u.EscapedPath(), "/v1.0/me/drive/root:/") &&
				strings.HasSuffix(u.EscapedPath(), ":/content")
		}
		return matched && (c.If == nil || c.If(edit{query, in.Body}))
	})
}

// shaping parameters only choose what the answer contains.
var shaping = []string{"alt", "fields", "opt_fields", "prettyPrint", "supportsAllDrives", "$select"}

// only accepts a request that sets nothing but these fields. Several services take
// a field from the address as well as from the body.
func only(names ...string) func(edit) bool {
	return func(e edit) bool {
		fields, ok := e.fields()
		if !ok {
			return false
		}
		for name := range fields {
			if !slices.Contains(names, name) {
				return false
			}
		}
		for name := range e.query {
			if !slices.Contains(names, name) && !slices.Contains(shaping, name) {
				return false
			}
		}
		return true
	}
}

// without accepts a request that has none of these fields at any depth.
func without(names ...string) func(edit) bool {
	var has func(any) bool
	has = func(value any) bool {
		switch value := value.(type) {
		case map[string]any:
			for name, child := range value {
				if slices.Contains(names, name) || has(child) {
					return true
				}
			}
		case []any:
			return slices.ContainsFunc(value, has)
		}
		return false
	}
	return func(e edit) bool {
		fields, ok := e.fields()
		return ok && !has(fields)
	}
}

// is accepts a request whose field has one of these values.
func is(name string, values ...string) func(edit) bool {
	return func(e edit) bool {
		fields, ok := e.fields()
		value, _ := fields[name].(string)
		return ok && slices.Contains(values, value)
	}
}

// gmailLabels leaves out the two labels that make Gmail delete a message later.
func gmailLabels(e edit) bool {
	if !only("ids", "addLabelIds", "removeLabelIds")(e) {
		return false
	}
	fields, _ := e.fields()
	added, list := fields["addLabelIds"].([]any)
	return (list || fields["addLabelIds"] == nil) && !slices.Contains(added, any("TRASH")) && !slices.Contains(added, any("SPAM"))
}

// googleEvent accepts these fields of an event when Google tells no guests.
func googleEvent(names ...string) func(edit) bool {
	allowed := only(append(names, "sendUpdates", "sendNotifications")...)
	return func(e edit) bool {
		return allowed(e) && slices.Contains([]string{"", "none"}, e.query.Get("sendUpdates")) &&
			slices.Contains([]string{"", "false"}, e.query.Get("sendNotifications"))
	}
}

// driveContent accepts new content alone: other uploads carry properties too, and
// a new folder can share the file.
func driveContent(e edit) bool {
	return e.query.Get("uploadType") == "media" && !e.query.Has("addParents") && !e.query.Has("removeParents")
}

// jiraEdit accepts an edit that emails nobody. Jira keeps the old values.
func jiraEdit(e edit) bool {
	return e.query.Get("notifyUsers") == "false" && only("fields", "update", "notifyUsers")(e) && without("comment", "worklog", "security")(e)
}

// confluenceEdit accepts a draft, or a new version of a page. Version 1 would
// publish a draft.
func confluenceEdit(e edit) bool {
	if !only("id", "status", "title", "body", "version")(e) {
		return false
	}
	fields, _ := e.fields()
	version, _ := fields["version"].(map[string]any)
	number, _ := version["number"].(float64)
	return fields["status"] == "draft" || fields["status"] == "current" && number > 1
}

// asanaTask looks inside the envelope that Asana puts around every body. A task
// given to somebody else would notify them.
func asanaTask(names ...string) func(edit) bool {
	return func(e edit) bool {
		fields, _ := e.fields()
		data, ok := fields["data"].(map[string]any)
		if !ok || !only("data")(e) {
			return false
		}
		for name, value := range data {
			if !slices.Contains(names, name) && (name != "assignee" || value != "me") {
				return false
			}
		}
		return true
	}
}

// mutations accepts a GraphQL request that runs only these.
func mutations(names ...string) func(edit) bool {
	return func(e edit) bool {
		text, certain := graphQLText(e.body)
		// Linear's issueArchive has an argument that deletes instead.
		if !certain || len(e.query) > 0 || strings.Contains(text, "trash") {
			return false
		}
		run, certain := rootFields(text)
		return certain && len(run) > 0 && !slices.ContainsFunc(run, func(name string) bool { return !slices.Contains(names, name) })
	}
}

var graphQLToken = regexp.MustCompile(`(?s)"""(?:\\"""|.)*?"""|"(?:\\.|[^"\\])*"|#[^\r\n]*|\.\.\.|[A-Za-z_][A-Za-z0-9_]*|[(){}:]`)

// rootFields names what the operations in a GraphQL document run, without their
// aliases. Fragments could hide more, so with one at this level it is not certain.
func rootFields(text string) ([]string, bool) {
	names := []string{}
	braces, parens := 0, 0
	tokens := graphQLToken.FindAllString(text, -1)
	for i, token := range tokens {
		switch {
		case token == "(":
			parens++
		case token == ")":
			parens--
		case parens > 0: // Arguments have braces and names of their own.
		case token == "{":
			braces++
		case token == "}":
			braces--
		case braces != 1 || token == ":" || token[0] == '#' || token[0] == '"':
		case token == "...":
			return nil, false
		case i+1 < len(tokens) && tokens[i+1] == ":": // An alias.
		default:
			names = append(names, token)
		}
	}
	return names, true
}

var googleChanges = []Change{
	{"POST", "/gmail/v1/users/*/messages/*/modify", gmailLabels},
	{"POST", "/gmail/v1/users/*/messages/batchModify", gmailLabels},
	{"POST", "/gmail/v1/users/*/threads/*/modify", gmailLabels},
	{"POST", "/gmail/v1/users/*/messages/*/untrash", nil},
	{"POST", "/gmail/v1/users/*/threads/*/untrash", nil},
	{"POST", "/gmail/v1/users/*/labels", nil},
	{"PATCH", "/gmail/v1/users/*/labels/*", nil},
	{"POST", "/gmail/v1/users/*/drafts", nil},
	{"PUT", "/gmail/v1/users/*/drafts/*", nil},
	{"POST", "/upload/gmail/v1/users/*/drafts", nil},
	{"PUT", "/upload/gmail/v1/users/*/drafts/*", nil},

	{"POST", "/calendar/v3/calendars/*/events", googleEvent("summary", "description", "location", "start", "end", "recurrence", "colorId", "reminders", "transparency")},
	// Calendar keeps no earlier version, so an edit may not replace long text, and
	// a new recurrence would drop the exceptions to the old one.
	{"PATCH", "/calendar/v3/calendars/*/events/*", googleEvent("summary", "location", "start", "end", "colorId", "reminders", "transparency")},

	{"POST", "/drive/v3/files", nil},
	{"POST", "/upload/drive/v3/files", nil},
	{"POST", "/drive/v3/files/*/copy", nil},
	{"PATCH", "/drive/v3/files/*", only("name", "starred")},
	{"PATCH", "/upload/drive/v3/files/*", driveContent},
	{"POST", "/v1/documents", nil},
	{"POST", "/v1/documents/*:batchUpdate", nil},
	{"POST", "/v1/presentations", nil},
	{"POST", "/v1/presentations/*:batchUpdate", nil},
	{"POST", "/v4/spreadsheets", nil},
	{"POST", "/v4/spreadsheets/*:batchUpdate", nil},
	{"PUT", "/v4/spreadsheets/*/values/*", nil},
	{"POST", "/v4/spreadsheets/*/values/*:append", nil},
	{"POST", "/v4/spreadsheets/*/values/*:clear", nil},
	{"POST", "/v4/spreadsheets/*/values:batchUpdate", nil},
	{"POST", "/v4/spreadsheets/*/values:batchClear", nil},
}

var outlookEvent = only("subject", "body", "start", "end", "isAllDay", "location", "locations", "recurrence", "categories", "importance", "sensitivity", "showAs", "isReminderOn", "reminderMinutesBeforeStart", "transactionId")

var microsoftChanges = []Change{
	// Outlook lets the text and recipients change only while it is a draft.
	{"PATCH", "/v1.0/me/messages/*", nil},
	{"POST", "/v1.0/me/messages", nil},
	{"POST", "/v1.0/me/messages/*/attachments", nil},
	{"POST", "/v1.0/me/messages/*/createReply", nil},
	{"POST", "/v1.0/me/messages/*/createReplyAll", nil},
	{"POST", "/v1.0/me/messages/*/createForward", nil},
	// Any other folder is given by an identifier, which may be that of the bin.
	{"POST", "/v1.0/me/messages/*/move", is("destinationId", "archive", "inbox")},
	{"POST", "/v1.0/me/mailFolders", nil},

	{"POST", "/v1.0/me/events", outlookEvent},
	{"POST", "/v1.0/me/calendar/events", outlookEvent},
	{"POST", "/v1.0/me/calendars/*/events", outlookEvent},
	// Outlook tells the guests of any other change by itself, and the request does
	// not show whether there are guests.
	{"PATCH", "/v1.0/me/events/*", only("categories", "isReminderOn", "reminderMinutesBeforeStart")},

	{"PUT", "/v1.0/me/drive/items/*/content", nil},
	{"PUT", "/v1.0/me/drive/root:/*:/content", nil},
	{"POST", "/v1.0/me/drive/root/children", only("name", "folder")},
	{"POST", "/v1.0/me/drive/items/*/children", only("name", "folder")},
	{"PATCH", "/v1.0/me/drive/items/*", only("name")},
}

var dropboxChanges = []Change{
	{"POST", "/2/files/upload", nil},
	{"POST", "/2/files/create_folder_v2", nil},
	{"POST", "/2/files/copy_v2", nil},
	{"POST", "/2/files/restore", nil},
}

// New content for a file is not here, because free Box accounts keep no versions.
var boxChanges = []Change{
	{"POST", "/api/2.0/files/content", nil},
	{"POST", "/2.0/folders", only("name", "parent")},
	{"POST", "/2.0/files/*/copy", only("name", "parent")},
	{"PUT", "/2.0/files/*", only("name", "tags")},
	{"PUT", "/2.0/folders/*", only("name", "tags")},
}

// Opening, closing and describing an issue writes to other people.
var githubChanges = []Change{
	{"POST", "/repos/*/*/issues/*/labels", nil},
	{"PUT", "/repos/*/*/issues/*/labels", nil},
	{"DELETE", "/repos/*/*/issues/*/labels/*", nil},
	{"PATCH", "/repos/*/*/issues/*", only("labels", "milestone", "title")},
	{"POST", "/graphql", mutations("addLabelsToLabelable", "removeLabelsFromLabelable")},
}

var gitlabChanges = []Change{
	{"PUT", "/api/v4/projects/*/issues/*", only("labels", "add_labels", "remove_labels", "milestone_id", "due_date", "title")},
	// The title of a merge request also says whether it is a draft.
	{"PUT", "/api/v4/projects/*/merge_requests/*", only("labels", "add_labels", "remove_labels", "milestone_id")},
}

var linearChanges = []Change{
	{"POST", "/graphql", mutations("issueAddLabel", "issueRemoveLabel", "issueArchive", "issueUnarchive")},
}

// Trello's activity log keeps the old values. "closed" is its word for archived.
var trelloChanges = []Change{
	{"POST", "/1/cards", only("idList", "name", "desc", "pos", "start", "due", "dueComplete", "idLabels")},
	{"PUT", "/1/cards/*", only("idList", "name", "desc", "pos", "start", "due", "dueComplete", "idLabels", "closed")},
	{"POST", "/1/cards/*/idLabels", nil},
	{"DELETE", "/1/cards/*/idLabels/*", nil},
	{"POST", "/1/cards/*/checklists", nil},
	{"PUT", "/1/cards/*/checkItem/*", only("state", "name", "pos")},
	{"POST", "/1/lists", nil},
	{"PUT", "/1/lists/*", only("name", "pos", "closed")},
}

// Notion keeps earlier versions of a page. It notifies people who are named, and
// "archived" is its old word for the bin.
var notionEdit = without("people", "mention", "archived", "in_trash", "erase_content")

var notionChanges = []Change{
	{"POST", "/v1/pages", notionEdit},
	{"PATCH", "/v1/pages/*", notionEdit},
	{"PATCH", "/v1/blocks/*", notionEdit},
	{"PATCH", "/v1/blocks/*/children", notionEdit},
}

var atlassianChanges = []Change{
	{"PUT", "/rest/api/3/issue/*", jiraEdit},
	{"POST", "/wiki/api/v2/pages", is("status", "draft")},
	{"PUT", "/wiki/api/v2/pages/*", confluenceEdit},
	{"POST", "/wiki/rest/api/content/*/label", nil},
	{"DELETE", "/wiki/rest/api/content/*/label/*", nil},
}

var asanaChanges = []Change{
	{"POST", "/api/1.0/tasks", asanaTask("name", "notes", "workspace", "projects", "parent", "tags", "start_on", "due_on", "due_at")},
	{"PUT", "/api/1.0/tasks/*", asanaTask("name", "completed", "start_on", "due_on", "due_at")},
	{"POST", "/api/1.0/tasks/*/addTag", nil},
	{"POST", "/api/1.0/tasks/*/removeTag", nil},
	{"POST", "/api/1.0/sections/*/addTask", nil},
}

var todoistChanges = []Change{
	{"POST", "/api/v1/tasks", only("content", "description", "project_id", "section_id", "parent_id", "order", "labels", "priority", "due_string", "due_date", "due_datetime", "due_lang", "duration", "duration_unit", "deadline_date")},
	// An update replaces the description for good, so it has to ask.
	{"POST", "/api/v1/tasks/*", only("content", "labels", "priority", "due_string", "due_date", "due_datetime", "due_lang", "duration", "duration_unit", "deadline_date")},
	{"POST", "/api/v1/tasks/*/close", nil},
	{"POST", "/api/v1/tasks/*/reopen", nil},
	{"POST", "/api/v1/projects", nil},
	{"POST", "/api/v1/projects/*/archive", nil},
	{"POST", "/api/v1/projects/*/unarchive", nil},
	{"POST", "/api/v1/labels", nil},
}

var clickupChanges = []Change{
	{"POST", "/api/v2/list/*/task", only("name", "description", "status", "priority", "tags", "parent", "start_date", "start_date_time", "due_date", "due_date_time", "time_estimate")},
	{"PUT", "/api/v2/task/*", only("name", "status", "priority", "start_date", "start_date_time", "due_date", "due_date_time", "time_estimate", "archived")},
	{"POST", "/api/v2/task/*/tag/*", nil},
	{"DELETE", "/api/v2/task/*/tag/*", nil},
}

// Airtable keeps the history of each record.
var airtableChanges = []Change{
	{"POST", "/v0/app*/*", nil},
	{"PATCH", "/v0/app*/*", nil},
	{"PATCH", "/v0/app*/*/*", nil},
}

// HubSpot keeps the history of each property, and notifies a new owner.
var hubspotChanges = []Change{
	{"POST", "/crm/v3/objects/contacts", without("hubspot_owner_id")},
	{"POST", "/crm/v3/objects/companies", without("hubspot_owner_id")},
	{"POST", "/crm/v3/objects/deals", without("hubspot_owner_id")},
	{"PATCH", "/crm/v3/objects/contacts/*", without("hubspot_owner_id")},
	{"PATCH", "/crm/v3/objects/companies/*", without("hubspot_owner_id")},
	{"PATCH", "/crm/v3/objects/deals/*", without("hubspot_owner_id")},
}

var mondayChanges = []Change{
	{"POST", "/v2", mutations("archive_item", "move_item_to_group")},
}

var sentryChanges = []Change{
	{"PUT", "/api/0/issues/*/", only("status", "statusDetails", "substatus", "hasSeen", "isBookmarked", "isSubscribed")},
	{"PUT", "/api/0/organizations/*/issues/*/", only("status", "statusDetails", "substatus", "hasSeen", "isBookmarked", "isSubscribed")},
}

var intercomChanges = []Change{
	{"POST", "/contacts/*/tags", nil},
	{"DELETE", "/contacts/*/tags/*", nil},
	{"POST", "/conversations/*/tags", nil},
	{"DELETE", "/conversations/*/tags/*", nil},
}
