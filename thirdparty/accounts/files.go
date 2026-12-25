package accounts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"kami/harness/clock"
)

const graph = "https://graph.microsoft.com/v1.0"

type graphPerson struct {
	Email struct{ Name, Address string } `json:"emailAddress"`
}

func (p graphPerson) text() string {
	return strings.TrimSpace(p.Email.Name + " <" + p.Email.Address + ">")
}

func listOutlook(ctx context.Context, c *Client, emit func(Item) error) error {
	skip := map[string]bool{}
	for _, name := range []string{"junkemail", "deleteditems"} {
		var folder struct{ ID string }
		if err := c.get(ctx, graph+"/me/mailFolders/"+name, url.Values{"$select": {"id"}}, &folder); err != nil {
			return err
		}
		skip[folder.ID] = true
	}
	address := graph + "/me/messages?" + url.Values{"$select": {"id,changeKey,subject,from,receivedDateTime,webLink,parentFolderId"}, "$top": {"500"}, "$orderby": {"receivedDateTime desc"}, "$filter": {"receivedDateTime ge " + clock.Now().UTC().AddDate(-1, 0, 0).Format(time.RFC3339)}}.Encode()
	for address != "" {
		var page struct {
			Value []struct {
				ID, Subject    string
				ChangeKey      string
				From           graphPerson
				Received       time.Time `json:"receivedDateTime"`
				Link           string    `json:"webLink"`
				ParentFolderID string
			}
			Next string `json:"@odata.nextLink"`
		}
		if err := c.get(ctx, address, nil, &page); err != nil {
			return err
		}
		for _, m := range page.Value {
			if skip[m.ParentFolderID] {
				continue
			}
			if err := emit(Item{ID: m.ID, Version: m.ChangeKey, Title: m.Subject, URL: m.Link, Author: m.From.text(), At: m.Received, Fetch: func(ctx context.Context, item *Item) error {
				r, err := c.raw(ctx, Request{Method: "GET", URL: graph + "/me/messages/" + url.PathEscape(m.ID), Query: url.Values{"$select": {"body,toRecipients"}}, Header: http.Header{"Prefer": {`outlook.body-content-type="text"`}}})
				var full struct {
					Body struct{ Content string }
					To   []graphPerson `json:"toRecipients"`
				}
				if err := c.decode(r, err, &full); err != nil {
					return err
				}
				to := []string{}
				for _, p := range full.To {
					to = append(to, p.text())
				}
				item.Text = "To: " + strings.Join(to, ", ") + "\n\n" + tidy(full.Body.Content)
				return nil
			}}); err != nil {
				return err
			}
		}
		address = page.Next
	}
	return nil
}

func listOutlookCalendar(ctx context.Context, c *Client, emit func(Item) error) error {
	now := clock.Now().UTC()
	address := graph + "/me/calendarView?" + url.Values{"startDateTime": {now.AddDate(0, -6, 0).Format(time.RFC3339)}, "endDateTime": {now.AddDate(1, 0, 0).Format(time.RFC3339)}, "$top": {"500"}, "$select": {"id,changeKey,subject,bodyPreview,start,end,isAllDay,isCancelled,showAs,responseStatus,location,organizer,attendees,webLink,lastModifiedDateTime,seriesMasterId"}}.Encode()
	for address != "" {
		var page struct {
			Value []struct {
				ID, Subject, ChangeKey, BodyPreview string
				Start, End                          struct{ DateTime, TimeZone string }
				Location                            struct{ DisplayName string }
				Organizer                           graphPerson
				Attendees                           []graphPerson
				IsAllDay, IsCancelled               bool
				ShowAs                              string
				ResponseStatus                      struct{ Response string }
				Link                                string    `json:"webLink"`
				Edited                              time.Time `json:"lastModifiedDateTime"`
				Series                              string    `json:"seriesMasterId"`
			}
			Next string `json:"@odata.nextLink"`
		}
		if err := c.get(ctx, address, nil, &page); err != nil {
			return err
		}
		for _, e := range page.Value {
			people := []string{}
			for _, p := range e.Attendees {
				people = append(people, p.text())
			}
			text := "When: " + e.Start.DateTime + " to " + e.End.DateTime + " " + e.Start.TimeZone + "\nWhere: " + e.Location.DisplayName + "\nWith: " + strings.Join(people, ", ") + "\n\n" + e.BodyPreview
			if err := emit(Item{ID: e.ID, Version: e.ChangeKey, Title: e.Subject, URL: e.Link, Author: e.Organizer.text(), At: parseTime(e.Start.DateTime), Edited: e.Edited, Series: e.Series, Ends: parseTime(e.End.DateTime),
				WholeDay: e.IsAllDay, Free: e.IsCancelled || e.ShowAs == "free" || e.ResponseStatus.Response == "declined", Text: text}); err != nil {
				return err
			}
		}
		address = page.Next
	}
	return nil
}

func listOneDrive(ctx context.Context, c *Client, emit func(Item) error) error {
	// Without a saved token, delta walks the whole drive.
	address := graph + "/me/drive/root/delta?" + url.Values{"$select": {"id,name,eTag,webUrl,size,lastModifiedDateTime,lastModifiedBy,file,deleted,parentReference"}, "$top": {"1000"}}.Encode()
	for address != "" {
		var page struct {
			Value []struct {
				ID, Name, ETag, WebURL string
				Size                   int64
				Modified               time.Time                                   `json:"lastModifiedDateTime"`
				By                     struct{ User struct{ DisplayName string } } `json:"lastModifiedBy"`
				File, Deleted          *struct{}
				Parent                 struct{ Path string } `json:"parentReference"`
			}
			Next string `json:"@odata.nextLink"`
		}
		if err := c.get(ctx, address, nil, &page); err != nil {
			return err
		}
		for _, f := range page.Value {
			if f.File == nil || f.Deleted != nil {
				continue
			}
			_, folder, _ := strings.Cut(f.Parent.Path, ":")
			item := Item{ID: f.ID, Version: f.ETag, Title: f.Name, URL: f.WebURL, Author: f.By.User.DisplayName, At: f.Modified, Text: "Folder: " + folder + "/"}
			if f.Size <= maxFile && readable(f.Name) {
				item.Fetch = fetchFile(c, graph+"/me/drive/items/"+url.PathEscape(f.ID)+"/content", nil, f.Name)
			}
			if err := emit(item); err != nil {
				return err
			}
		}
		address = page.Next
	}
	return nil
}

// asciiJSON encodes a value for a header, where Dropbox takes its arguments.
func asciiJSON(v any) string {
	data, _ := json.Marshal(v)
	var out strings.Builder
	for _, r := range string(data) {
		if r < 0x7f {
			out.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			out.WriteString(`\u` + ("0000" + strconv.FormatInt(int64(unit), 16))[len(strconv.FormatInt(int64(unit), 16)):])
		}
	}
	return out.String()
}

func listDropbox(ctx context.Context, c *Client, emit func(Item) error) error {
	const api = "https://api.dropboxapi.com/2/files/list_folder"
	address, body := api, map[string]any{"path": "", "recursive": true, "limit": 2000}
	for {
		var page struct {
			Entries []struct {
				Tag      string `json:".tag"`
				ID, Name string
				Rev      string
				Path     string `json:"path_display"`
				Size     int64
				Modified time.Time `json:"server_modified"`
			}
			Cursor string
			More   bool `json:"has_more"`
		}
		if err := c.post(ctx, address, body, &page); err != nil {
			return err
		}
		for _, f := range page.Entries {
			if f.Tag != "file" {
				continue
			}
			link := url.URL{Scheme: "https", Host: "www.dropbox.com", Path: "/home" + f.Path}
			item := Item{ID: f.ID, Version: f.Rev, Title: f.Name, URL: link.String(), At: f.Modified, Text: "Path: " + f.Path}
			if f.Size <= maxFile && readable(f.Name) {
				item.Fetch = func(ctx context.Context, item *Item) error {
					r, err := c.raw(ctx, Request{Method: "POST", URL: "https://content.dropboxapi.com/2/files/download", Header: http.Header{"Dropbox-Api-Arg": {asciiJSON(map[string]string{"path": f.ID})}}, Limit: maxFile})
					if err != nil {
						return err
					}
					item.Text += "\n\n" + FileText(ctx, f.Name, r.Body)
					return nil
				}
			}
			if err := emit(item); err != nil {
				return err
			}
		}
		if !page.More {
			return nil
		}
		address, body = api+"/continue", map[string]any{"cursor": page.Cursor}
	}
}

func listBox(ctx context.Context, c *Client, emit func(Item) error) error {
	const api = "https://api.box.com/2.0/"
	type folder struct{ id, path string }
	for queue := []folder{{"0", "/"}}; len(queue) > 0; queue = queue[1:] {
		here := queue[0]
		query := url.Values{"limit": {"1000"}, "usemarker": {"true"}, "fields": {"id,type,name,etag,size,modified_at,modified_by"}}
		for {
			var page struct {
				Entries []struct {
					ID, Type, Name, ETag string
					Size                 int64
					Modified             time.Time             `json:"modified_at"`
					By                   struct{ Name string } `json:"modified_by"`
				}
				Next string `json:"next_marker"`
			}
			if err := c.get(ctx, api+"folders/"+here.id+"/items", query, &page); err != nil {
				return err
			}
			for _, f := range page.Entries {
				if f.Type == "folder" {
					queue = append(queue, folder{f.ID, here.path + f.Name + "/"})
				}
				if f.Type != "file" {
					continue
				}
				item := Item{ID: f.ID, Version: f.ETag + f.Modified.String(), Title: f.Name, URL: "https://app.box.com/file/" + f.ID, Author: f.By.Name, At: f.Modified, Text: "Folder: " + here.path}
				if f.Size <= maxFile && readable(f.Name) {
					item.Fetch = fetchFile(c, api+"files/"+f.ID+"/content", nil, f.Name)
				}
				if err := emit(item); err != nil {
					return err
				}
			}
			if page.Next == "" {
				break
			}
			query.Set("marker", page.Next)
		}
	}
	return nil
}
