package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type githubUser struct{ Login string }

// githubPages follows numbered pages until one is not full.
func githubPages[T any](ctx context.Context, c *Client, address string, query url.Values, each func(T) error) error {
	query.Set("per_page", "100")
	for page := 1; ; page++ {
		query.Set("page", strconv.Itoa(page))
		rows := []T{}
		if err := c.get(ctx, address, query, &rows); err != nil {
			return err
		}
		for _, row := range rows {
			if err := each(row); err != nil {
				return err
			}
		}
		if len(rows) < 100 {
			return nil
		}
	}
}

func listGitHubIssues(ctx context.Context, c *Client, emit func(Item) error) error {
	const api = "https://api.github.com"
	type issue struct {
		Title, Body, State string
		Number, Comments   int
		HTML               string    `json:"html_url"`
		Updated            time.Time `json:"updated_at"`
		User               githubUser
		Assignees          []githubUser
		Labels             []struct{ Name string }
		Repository         struct {
			FullName string `json:"full_name"`
		}
		PullRequest *struct{} `json:"pull_request"`
	}
	return githubPages(ctx, c, api+"/issues", url.Values{"filter": {"all"}, "state": {"all"}, "sort": {"updated"}}, func(i issue) error {
		kind := "Issue"
		if i.PullRequest != nil {
			kind = "Pull request"
		}
		labels, assignees := []string{}, []string{}
		for _, l := range i.Labels {
			labels = append(labels, l.Name)
		}
		for _, u := range i.Assignees {
			assignees = append(assignees, u.Login)
		}
		ref := fmt.Sprintf("%s#%d", i.Repository.FullName, i.Number)
		item := Item{ID: ref, Version: i.Updated.String(), Title: i.Title, URL: i.HTML, Author: i.User.Login, At: i.Updated,
			Text: fmt.Sprintf("%s %s, %s\nLabels: %s\nAssigned: %s\n\n%s", kind, ref, i.State, strings.Join(labels, ", "), strings.Join(assignees, ", "), i.Body)}
		if i.Comments > 0 {
			item.Fetch = func(ctx context.Context, item *Item) error {
				type comment struct {
					Body string
					User githubUser
				}
				return githubPages(ctx, c, fmt.Sprintf("%s/repos/%s/issues/%d/comments", api, i.Repository.FullName, i.Number), url.Values{}, func(v comment) error {
					item.Text += "\n\n" + v.User.Login + ": " + v.Body
					return nil
				})
			}
		}
		return emit(item)
	})
}

func listGitHubRepositories(ctx context.Context, c *Client, emit func(Item) error) error {
	type repository struct {
		FullName    string `json:"full_name"`
		Description string
		HTML        string    `json:"html_url"`
		Pushed      time.Time `json:"pushed_at"`
		Language    string
		Topics      []string
		Owner       githubUser
	}
	return githubPages(ctx, c, "https://api.github.com/user/repos", url.Values{"sort": {"pushed"}}, func(r repository) error {
		return emit(Item{ID: r.FullName, Version: r.Pushed.String(), Title: r.FullName, URL: r.HTML, Author: r.Owner.Login, At: r.Pushed,
			Text: r.Description + "\nLanguage: " + r.Language + "\nTopics: " + strings.Join(r.Topics, ", "),
			Fetch: func(ctx context.Context, item *Item) error {
				out, err := c.raw(ctx, Request{Method: "GET", URL: "https://api.github.com/repos/" + r.FullName + "/readme", Header: http.Header{"Accept": {"application/vnd.github.raw+json"}}})
				if gone(err) {
					return nil
				}
				if err == nil {
					item.Text += "\n\n" + string(out.Body)
				}
				return err
			}})
	})
}

func gone(err error) bool {
	var refused *Error
	return errors.As(err, &refused) && (refused.Status == 404 || refused.Status == 410)
}

func gitlab[T any](ctx context.Context, c *Client, path string, query url.Values, each func(T) error) error {
	query.Set("per_page", "100")
	for page := "1"; page != ""; {
		query.Set("page", page)
		r, err := c.raw(ctx, Request{Method: "GET", URL: "https://" + c.Values["site"] + "/api/v4/" + path, Query: query})
		rows := []T{}
		if err := c.decode(r, err, &rows); err != nil {
			return err
		}
		for _, row := range rows {
			if err := each(row); err != nil {
				return err
			}
		}
		page = r.Header.Get("X-Next-Page")
	}
	return nil
}

func listGitLab(ctx context.Context, c *Client, emit func(Item) error) error {
	type thing struct {
		ID                        int64
		Title, Description, State string
		WebURL                    string    `json:"web_url"`
		Updated                   time.Time `json:"updated_at"`
		Author                    struct{ Name string }
		Labels                    []string
	}
	for _, kind := range []string{"issues", "merge_requests"} {
		for _, scope := range []string{"assigned_to_me", "created_by_me"} {
			err := gitlab(ctx, c, kind, url.Values{"scope": {scope}, "order_by": {"updated_at"}}, func(t thing) error {
				return emit(Item{ID: fmt.Sprintf("%s/%d", kind, t.ID), Version: t.Updated.String(), Title: t.Title, URL: t.WebURL, Author: t.Author.Name, At: t.Updated, Text: "State: " + t.State + "\nLabels: " + strings.Join(t.Labels, ", ") + "\n\n" + t.Description})
			})
			if err != nil {
				return err
			}
		}
	}
	type project struct {
		ID          int64
		Description string
		Name        string    `json:"path_with_namespace"`
		WebURL      string    `json:"web_url"`
		Active      time.Time `json:"last_activity_at"`
	}
	return gitlab(ctx, c, "projects", url.Values{"membership": {"true"}}, func(p project) error {
		return emit(Item{ID: fmt.Sprintf("projects/%d", p.ID), Version: p.Active.String(), Title: p.Name, URL: p.WebURL, At: p.Active, Text: "Project\n\n" + p.Description})
	})
}

const linearAPI = "https://api.linear.app/graphql"

type linearPage[T any] struct {
	Nodes    []T
	PageInfo struct {
		HasNextPage bool
		EndCursor   string
	}
}

func linear[T any](ctx context.Context, c *Client, field, selection string, each func(T) error) error {
	query := `query($after:String){` + field + `(first:50,after:$after,orderBy:updatedAt){nodes{` + selection + `} pageInfo{hasNextPage endCursor}}}`
	variables := map[string]any{}
	for {
		out := map[string]linearPage[T]{}
		if err := c.graphql(ctx, linearAPI, query, variables, &out); err != nil {
			return err
		}
		page := out[field]
		for _, row := range page.Nodes {
			if err := each(row); err != nil {
				return err
			}
		}
		if !page.PageInfo.HasNextPage {
			return nil
		}
		variables["after"] = page.PageInfo.EndCursor
	}
}

func listLinearIssues(ctx context.Context, c *Client, emit func(Item) error) error {
	type name struct{ Name string }
	type issue struct {
		ID, Identifier, Title, Description, URL string
		UpdatedAt                               time.Time
		State, Team                             name
		Assignee, Creator, Project              *name
		DueDate                                 string
		Comments                                struct {
			Nodes []struct {
				Body string
				User *name
			}
		}
	}
	text := func(n *name) string {
		if n == nil {
			return ""
		}
		return n.Name
	}
	return linear(ctx, c, "issues", "id identifier title description url updatedAt dueDate state{name} team{name} assignee{name} creator{name} project{name} comments(first:20){nodes{body user{name}}}", func(i issue) error {
		body := fmt.Sprintf("%s, %s\nTeam: %s\nProject: %s\nAssigned: %s\nDue: %s\n\n%s", i.Identifier, i.State.Name, i.Team.Name, text(i.Project), text(i.Assignee), i.DueDate, i.Description)
		for _, comment := range i.Comments.Nodes {
			body += "\n\n" + text(comment.User) + ": " + comment.Body
		}
		return emit(Item{ID: i.ID, Version: i.UpdatedAt.String(), Title: i.Identifier + " " + i.Title, URL: i.URL, Author: text(i.Creator), At: i.UpdatedAt, Text: body})
	})
}

func listLinearDocuments(ctx context.Context, c *Client, emit func(Item) error) error {
	type row struct {
		ID, Name, Title, Description, Content, URL string
		UpdatedAt                                  time.Time
	}
	for field, selection := range map[string]string{"projects": "id name description content url updatedAt", "documents": "id title content url updatedAt"} {
		if err := linear(ctx, c, field, selection, func(r row) error {
			return emit(Item{ID: r.ID, Version: r.UpdatedAt.String(), Title: r.Name + r.Title, URL: r.URL, At: r.UpdatedAt, Text: r.Description + "\n\n" + r.Content})
		}); err != nil {
			return err
		}
	}
	return nil
}

func listTrello(ctx context.Context, c *Client, emit func(Item) error) error {
	const api = "https://api.trello.com/1/"
	var boards []struct{ ID, Name string }
	if err := c.get(ctx, api+"members/me/boards", url.Values{"filter": {"open"}, "fields": {"name"}}, &boards); err != nil {
		return err
	}
	for _, board := range boards {
		var lists []struct{ ID, Name string }
		if err := c.get(ctx, api+"boards/"+board.ID+"/lists", url.Values{"filter": {"all"}, "fields": {"name"}}, &lists); err != nil {
			return err
		}
		names := map[string]string{}
		for _, l := range lists {
			names[l.ID] = l.Name
		}
		var cards []struct {
			ID, Name, Desc, URL, IDList, Due string
			Active                           time.Time `json:"dateLastActivity"`
			Labels                           []struct{ Name string }
			Actions                          []struct {
				Data   struct{ Text string }
				Member struct{ FullName string } `json:"memberCreator"`
			}
		}
		if err := c.get(ctx, api+"boards/"+board.ID+"/cards", url.Values{"filter": {"visible"}, "fields": {"name,desc,url,idList,due,dateLastActivity,labels"}, "actions": {"commentCard"}}, &cards); err != nil {
			return err
		}
		for _, card := range cards {
			labels := []string{}
			for _, l := range card.Labels {
				labels = append(labels, l.Name)
			}
			text := "Board: " + board.Name + "\nList: " + names[card.IDList] + "\nLabels: " + strings.Join(labels, ", ") + "\nDue: " + card.Due + "\n\n" + card.Desc
			for _, a := range card.Actions {
				text += "\n\n" + a.Member.FullName + ": " + a.Data.Text
			}
			// Moving a list changes a card's place without touching the card.
			if err := emit(Item{ID: card.ID, Version: card.Active.String() + names[card.IDList], Title: card.Name, URL: card.URL, At: card.Active, Text: text}); err != nil {
				return err
			}
		}
	}
	return nil
}

type notionText []struct {
	Plain string `json:"plain_text"`
}

func (t notionText) text() string {
	out := ""
	for _, part := range t {
		out += part.Plain
	}
	return out
}

// notionValue describes a property of a database entry.
func notionValue(raw json.RawMessage) (kind, text string) {
	var head struct{ Type string }
	fields := map[string]json.RawMessage{}
	if json.Unmarshal(raw, &head) != nil || json.Unmarshal(raw, &fields) != nil {
		return "", ""
	}
	value := fields[head.Type]
	var rich notionText
	var named struct{ Name, Start, End string }
	var many []struct{ Name string }
	switch head.Type {
	case "title", "rich_text":
		_ = json.Unmarshal(value, &rich)
		text = rich.text()
	case "select", "status", "date":
		_ = json.Unmarshal(value, &named)
		text = strings.TrimSpace(named.Name + named.Start + " " + named.End)
	case "multi_select", "people":
		_ = json.Unmarshal(value, &many)
		names := []string{}
		for _, m := range many {
			names = append(names, m.Name)
		}
		text = strings.Join(names, ", ")
	case "number", "checkbox", "url", "email", "phone_number":
		text = strings.Trim(string(value), `"`)
	}
	if text == "null" {
		text = ""
	}
	return head.Type, text
}

func listNotion(ctx context.Context, c *Client, emit func(Item) error) error {
	const api = "https://api.notion.com/v1/"
	body := map[string]any{"page_size": 100, "sort": map[string]string{"direction": "descending", "timestamp": "last_edited_time"}}
	for {
		var page struct {
			Results []struct {
				Object, ID, URL string
				Edited          time.Time `json:"last_edited_time"`
				Archived        bool
				Title           notionText
				Properties      map[string]json.RawMessage
			}
			Next string `json:"next_cursor"`
		}
		if err := c.post(ctx, api+"search", body, &page); err != nil {
			return err
		}
		for _, p := range page.Results {
			if p.Archived {
				continue
			}
			item := Item{ID: p.ID, Version: p.Edited.String(), Title: p.Title.text(), URL: p.URL, At: p.Edited}
			if p.Object == "page" {
				names := []string{}
				for name := range p.Properties {
					names = append(names, name)
				}
				slices.Sort(names)
				for _, name := range names {
					if kind, value := notionValue(p.Properties[name]); kind == "title" {
						item.Title = value
					} else if value != "" {
						item.Text += name + ": " + value + "\n"
					}
				}
				item.Fetch = func(ctx context.Context, item *Item) error {
					left := 60 // requests for one page
					text, err := notionBlocks(ctx, c, p.ID, 0, &left)
					item.Text += "\n" + text
					return err
				}
			}
			if item.Title == "" {
				item.Title = "Untitled"
			}
			if err := emit(item); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		body["start_cursor"] = page.Next
	}
}

func notionBlocks(ctx context.Context, c *Client, id string, depth int, left *int) (string, error) {
	var out strings.Builder
	query := url.Values{"page_size": {"100"}}
	for *left > 0 {
		*left--
		var page struct {
			Results []json.RawMessage
			Next    string `json:"next_cursor"`
		}
		if err := c.get(ctx, "https://api.notion.com/v1/blocks/"+id+"/children", query, &page); err != nil {
			return out.String(), err
		}
		for _, raw := range page.Results {
			var head struct {
				ID, Type string
				Children bool `json:"has_children"`
			}
			fields := map[string]json.RawMessage{}
			if json.Unmarshal(raw, &head) != nil || json.Unmarshal(raw, &fields) != nil {
				continue
			}
			var content struct {
				Text  notionText   `json:"rich_text"`
				Cells []notionText `json:"cells"`
				Title string       `json:"title"`
			}
			_ = json.Unmarshal(fields[head.Type], &content)
			line := content.Text.text() + content.Title
			for _, cell := range content.Cells {
				line += cell.text() + "\t"
			}
			if line != "" {
				out.WriteString(strings.Repeat("  ", depth) + line + "\n")
			}
			// Child pages are entries of their own.
			if head.Children && depth < 4 && head.Type != "child_page" && head.Type != "child_database" {
				text, err := notionBlocks(ctx, c, head.ID, depth+1, left)
				out.WriteString(text)
				if err != nil {
					return out.String(), err
				}
			}
		}
		if page.Next == "" {
			break
		}
		query.Set("start_cursor", page.Next)
	}
	return out.String(), nil
}

// documentText reads Atlassian's rich text format.
func documentText(raw json.RawMessage) string {
	var out strings.Builder
	var walk func(json.RawMessage)
	walk = func(raw json.RawMessage) {
		var node struct {
			Type, Text string
			Content    []json.RawMessage
			Attrs      struct{ Text string }
		}
		if json.Unmarshal(raw, &node) != nil {
			return
		}
		out.WriteString(node.Text + node.Attrs.Text)
		for _, child := range node.Content {
			walk(child)
		}
		switch node.Type {
		case "paragraph", "heading", "listItem", "codeBlock", "tableRow", "hardBreak":
			out.WriteByte('\n')
		}
	}
	walk(raw)
	return tidy(out.String())
}

func listJira(ctx context.Context, c *Client, emit func(Item) error) error {
	site := "https://" + c.Values["site"]
	body := map[string]any{"jql": "updated >= -365d ORDER BY updated DESC", "maxResults": 100, "fields": []string{"summary", "description", "status", "assignee", "reporter", "project", "updated", "duedate", "labels", "comment"}}
	for {
		type person struct{ DisplayName string }
		var page struct {
			Issues []struct {
				Key    string
				Fields struct {
					Summary, Updated, DueDate string
					Description               json.RawMessage
					Status, Project           struct{ Name string }
					Assignee, Reporter        person
					Labels                    []string
					Comment                   struct {
						Comments []struct {
							Author person
							Body   json.RawMessage
						}
					}
				}
			}
			Next string `json:"nextPageToken"`
		}
		if err := c.post(ctx, site+"/rest/api/3/search/jql", body, &page); err != nil {
			if gone(err) { // The site has no Jira.
				return nil
			}
			return err
		}
		for _, i := range page.Issues {
			f := i.Fields
			text := fmt.Sprintf("%s, %s\nProject: %s\nAssigned: %s\nDue: %s\nLabels: %s\n\n%s", i.Key, f.Status.Name, f.Project.Name, f.Assignee.DisplayName, f.DueDate, strings.Join(f.Labels, ", "), documentText(f.Description))
			for _, comment := range f.Comment.Comments {
				text += "\n\n" + comment.Author.DisplayName + ": " + documentText(comment.Body)
			}
			if err := emit(Item{ID: i.Key, Version: f.Updated, Title: i.Key + " " + f.Summary, URL: site + "/browse/" + i.Key, Author: f.Reporter.DisplayName, At: parseTime(f.Updated), Text: text}); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		body["nextPageToken"] = page.Next
	}
}

func listConfluence(ctx context.Context, c *Client, emit func(Item) error) error {
	site := "https://" + c.Values["site"]
	for address := site + "/wiki/api/v2/pages?limit=250&sort=-modified-date"; address != ""; {
		var page struct {
			Results []struct {
				ID, Title string
				Version   struct {
					Number  int
					Created time.Time `json:"createdAt"`
				}
				Links struct{ WebUI string } `json:"_links"`
			}
			Links struct{ Next string } `json:"_links"`
		}
		if err := c.get(ctx, address, nil, &page); err != nil {
			if gone(err) {
				return nil
			}
			return err
		}
		for _, p := range page.Results {
			if err := emit(Item{ID: p.ID, Version: strconv.Itoa(p.Version.Number), Title: p.Title, URL: site + "/wiki" + p.Links.WebUI, At: p.Version.Created, Fetch: func(ctx context.Context, item *Item) error {
				var full struct {
					Body struct{ Storage struct{ Value string } }
				}
				if err := c.get(ctx, site+"/wiki/api/v2/pages/"+p.ID, url.Values{"body-format": {"storage"}}, &full); err != nil {
					return err
				}
				item.Text = htmlText(full.Body.Storage.Value)
				return nil
			}}); err != nil {
				return err
			}
		}
		address = ""
		if page.Links.Next != "" {
			address = site + page.Links.Next
		}
	}
	return nil
}

func listAsana(ctx context.Context, c *Client, emit func(Item) error) error {
	const api = "https://app.asana.com/api/1.0/"
	var me struct {
		Data struct{ Workspaces []struct{ GID, Name string } }
	}
	if err := c.get(ctx, api+"users/me", nil, &me); err != nil {
		return err
	}
	for _, workspace := range me.Data.Workspaces {
		query := url.Values{"assignee": {"me"}, "workspace": {workspace.GID}, "limit": {"100"}, "opt_fields": {"name,notes,modified_at,permalink_url,completed,due_on,projects.name"}}
		for {
			var page struct {
				Data []struct {
					GID, Name, Notes string
					Modified         time.Time `json:"modified_at"`
					Link             string    `json:"permalink_url"`
					Completed        bool
					Due              string `json:"due_on"`
					Projects         []struct{ Name string }
				}
				Next *struct{ Offset string } `json:"next_page"`
			}
			if err := c.get(ctx, api+"tasks", query, &page); err != nil {
				return err
			}
			for _, t := range page.Data {
				projects := []string{}
				for _, p := range t.Projects {
					projects = append(projects, p.Name)
				}
				if err := emit(Item{ID: t.GID, Version: t.Modified.String(), Title: t.Name, URL: t.Link, At: t.Modified, Text: fmt.Sprintf("Workspace: %s\nProjects: %s\nCompleted: %t\nDue: %s\n\n%s", workspace.Name, strings.Join(projects, ", "), t.Completed, t.Due, t.Notes)}); err != nil {
					return err
				}
			}
			if page.Next == nil {
				break
			}
			query.Set("offset", page.Next.Offset)
		}
	}
	return nil
}

func todoist[T any](ctx context.Context, c *Client, name string, each func(T) error) error {
	query := url.Values{"limit": {"200"}}
	for {
		var page struct {
			Results []T
			Next    string `json:"next_cursor"`
		}
		if err := c.get(ctx, "https://api.todoist.com/api/v1/"+name, query, &page); err != nil {
			return err
		}
		for _, row := range page.Results {
			if err := each(row); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		query.Set("cursor", page.Next)
	}
}

func listTodoist(ctx context.Context, c *Client, emit func(Item) error) error {
	projects := map[string]string{}
	if err := todoist(ctx, c, "projects", func(p struct{ ID, Name string }) error { projects[p.ID] = p.Name; return nil }); err != nil {
		return err
	}
	type task struct {
		ID, Content, Description string
		ProjectID                string `json:"project_id"`
		Labels                   []string
		Due                      *struct{ Date, String string }
	}
	return todoist(ctx, c, "tasks", func(t task) error {
		due := ""
		item := Item{ID: t.ID, Title: t.Content, URL: "https://app.todoist.com/app/task/" + t.ID}
		if t.Due != nil {
			due, item.At = t.Due.Date+" "+t.Due.String, parseTime(t.Due.Date)
		}
		item.Text = "Project: " + projects[t.ProjectID] + "\nDue: " + due + "\nLabels: " + strings.Join(t.Labels, ", ") + "\n\n" + t.Description
		return emit(item)
	})
}

func listClickUp(ctx context.Context, c *Client, emit func(Item) error) error {
	const api = "https://api.clickup.com/api/v2/team"
	var teams struct{ Teams []struct{ ID, Name string } }
	if err := c.get(ctx, api, nil, &teams); err != nil {
		return err
	}
	for _, team := range teams.Teams {
		for number := 0; ; number++ {
			var page struct {
				Tasks []struct {
					ID, Name, URL string
					Text          string `json:"text_content"`
					Updated       string `json:"date_updated"`
					Status        struct{ Status string }
					List          struct{ Name string }
					Creator       struct{ Username string }
				}
				Last bool `json:"last_page"`
			}
			if err := c.get(ctx, api+"/"+team.ID+"/task", url.Values{"page": {strconv.Itoa(number)}, "include_closed": {"true"}, "subtasks": {"true"}, "order_by": {"updated"}}, &page); err != nil {
				return err
			}
			for _, t := range page.Tasks {
				ms, _ := strconv.ParseInt(t.Updated, 10, 64)
				if err := emit(Item{ID: t.ID, Version: t.Updated, Title: t.Name, URL: t.URL, Author: t.Creator.Username, At: time.UnixMilli(ms), Text: "Workspace: " + team.Name + "\nList: " + t.List.Name + "\nStatus: " + t.Status.Status + "\n\n" + t.Text}); err != nil {
					return err
				}
			}
			if page.Last || len(page.Tasks) == 0 {
				break
			}
		}
	}
	return nil
}

func listAirtable(ctx context.Context, c *Client, emit func(Item) error) error {
	const api = "https://api.airtable.com/v0/"
	bases := url.Values{}
	for {
		var list struct {
			Bases  []struct{ ID, Name string }
			Offset string
		}
		if err := c.get(ctx, api+"meta/bases", bases, &list); err != nil {
			return err
		}
		for _, base := range list.Bases {
			var schema struct {
				Tables []struct {
					ID, Name string
					Primary  string `json:"primaryFieldId"`
					Fields   []struct{ ID, Name string }
				}
			}
			if err := c.get(ctx, api+"meta/bases/"+base.ID+"/tables", nil, &schema); err != nil {
				return err
			}
			for _, table := range schema.Tables {
				query := url.Values{"pageSize": {"100"}, "returnFieldsByFieldId": {"true"}}
				for {
					var page struct {
						Records []struct {
							ID      string
							Created time.Time `json:"createdTime"`
							Fields  map[string]any
						}
						Offset string
					}
					if err := c.get(ctx, api+base.ID+"/"+table.ID, query, &page); err != nil {
						return err
					}
					for _, r := range page.Records {
						title, text := "", "Base: "+base.Name+"\nTable: "+table.Name+"\n"
						for _, f := range table.Fields {
							value, found := r.Fields[f.ID]
							if !found {
								continue
							}
							shown, plain := value.(string)
							if !plain {
								data, _ := json.Marshal(value)
								shown = string(data)
							}
							if f.ID == table.Primary {
								title = shown
							}
							text += "\n" + f.Name + ": " + shown
						}
						if err := emit(Item{ID: base.ID + "/" + table.ID + "/" + r.ID, Title: title, URL: "https://airtable.com/" + base.ID + "/" + table.ID + "/" + r.ID, At: r.Created, Text: text}); err != nil {
							return err
						}
					}
					if page.Offset == "" {
						break
					}
					query.Set("offset", page.Offset)
				}
			}
		}
		if list.Offset == "" {
			return nil
		}
		bases.Set("offset", list.Offset)
	}
}

func listHubSpot(ctx context.Context, c *Client, emit func(Item) error) error {
	for _, kind := range []struct{ name, title, fields string }{
		{"contacts", "firstname lastname", "firstname,lastname,email,phone,company,jobtitle,lifecyclestage"},
		{"companies", "name", "name,domain,industry,phone,city,country,description"},
		{"deals", "dealname", "dealname,amount,dealstage,closedate,pipeline,description"},
	} {
		query := url.Values{"limit": {"100"}, "properties": {kind.fields}}
		for {
			var page struct {
				Results []struct {
					ID         string
					Properties map[string]string
					Updated    time.Time `json:"updatedAt"`
				}
				Paging struct{ Next struct{ After string } }
			}
			if err := c.get(ctx, "https://api.hubapi.com/crm/v3/objects/"+kind.name, query, &page); err != nil {
				return err
			}
			for _, r := range page.Results {
				title, text := "", "HubSpot "+kind.name+"\n"
				for _, f := range strings.Fields(kind.title) {
					title = strings.TrimSpace(title + " " + r.Properties[f])
				}
				for _, f := range strings.Split(kind.fields, ",") {
					if r.Properties[f] != "" {
						text += "\n" + f + ": " + r.Properties[f]
					}
				}
				if err := emit(Item{ID: kind.name + "/" + r.ID, Version: r.Updated.String(), Title: title, At: r.Updated, Text: text}); err != nil {
					return err
				}
			}
			if page.Paging.Next.After == "" {
				break
			}
			query.Set("after", page.Paging.Next.After)
		}
	}
	return nil
}
