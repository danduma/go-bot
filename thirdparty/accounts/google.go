package accounts

import (
	"context"
	"encoding/base64"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"kami/harness/clock"
)

const gmailAPI = "https://gmail.googleapis.com/gmail/v1/users/me/"

type gmailPart struct {
	MIME     string `json:"mimeType"`
	Filename string `json:"filename"`
	Headers  []struct{ Name, Value string }
	Body     struct{ Data string }
	Parts    []gmailPart
}

func (p gmailPart) header(name string) string {
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

func (p gmailPart) text() string {
	plain, rich, files := "", "", ""
	var walk func(gmailPart)
	walk = func(p gmailPart) {
		if p.Filename != "" {
			files += "\n[attachment: " + p.Filename + "]"
			return
		}
		data, _ := base64.RawURLEncoding.DecodeString(strings.TrimRight(p.Body.Data, "="))
		switch p.MIME {
		case "text/plain":
			plain += string(data) + "\n"
		case "text/html":
			rich += string(data)
		}
		for _, child := range p.Parts {
			walk(child)
		}
	}
	walk(p)
	if strings.TrimSpace(plain) == "" {
		plain = htmlText(rich)
	}
	return tidy(strings.ToValidUTF8(plain, "")) + files
}

func listGmail(ctx context.Context, c *Client, emit func(Item) error) error {
	query := url.Values{"maxResults": {"500"}, "q": {"newer_than:1y -in:spam -in:trash"}}
	for {
		var page struct {
			Messages []struct{ ID string }
			Next     string `json:"nextPageToken"`
		}
		if err := c.get(ctx, gmailAPI+"messages", query, &page); err != nil {
			return err
		}
		for _, m := range page.Messages {
			// A message never changes, so its identifier is its version.
			if err := emit(Item{ID: m.ID, Version: m.ID, URL: "https://mail.google.com/mail/#all/" + m.ID, Fetch: func(ctx context.Context, item *Item) error {
				var full struct {
					Date    string `json:"internalDate"`
					Payload gmailPart
				}
				if err := c.get(ctx, gmailAPI+"messages/"+m.ID, url.Values{"format": {"full"}}, &full); err != nil {
					return err
				}
				item.Title, item.Author = full.Payload.header("Subject"), full.Payload.header("From")
				if ms, err := strconv.ParseInt(full.Date, 10, 64); err == nil {
					item.At = time.UnixMilli(ms)
				}
				item.Text = "To: " + full.Payload.header("To") + "\n\n" + full.Payload.text()
				return nil
			}}); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		query.Set("pageToken", page.Next)
	}
}

type calendarTime struct {
	Date     string `json:"date"`
	DateTime string `json:"dateTime"`
}

func (t calendarTime) text() string { return t.Date + t.DateTime }

func listGoogleCalendar(ctx context.Context, c *Client, emit func(Item) error) error {
	const api = "https://www.googleapis.com/calendar/v3/"
	calendars := url.Values{"maxResults": {"250"}}
	for {
		var list struct {
			Items []struct{ ID, Summary, AccessRole string }
			Next  string `json:"nextPageToken"`
		}
		if err := c.get(ctx, api+"users/me/calendarList", calendars, &list); err != nil {
			return err
		}
		for _, calendar := range list.Items {
			now := clock.Now().UTC()
			query := url.Values{"singleEvents": {"true"}, "maxResults": {"2500"}, "timeMin": {now.AddDate(0, -6, 0).Format(time.RFC3339)}, "timeMax": {now.AddDate(1, 0, 0).Format(time.RFC3339)}}
			for {
				var page struct {
					Items []struct {
						ID, Summary, Description, Location, Updated string
						Link                                        string `json:"htmlLink"`
						Series                                      string `json:"recurringEventId"`
						Start, End                                  calendarTime
						Organizer                                   struct{ Email, DisplayName string }
						Transparency                                string
						Attendees                                   []struct {
							Email, DisplayName, ResponseStatus string
							Self                               bool
						}
					}
					Next string `json:"nextPageToken"`
				}
				if err := c.get(ctx, api+"calendars/"+url.PathEscape(calendar.ID)+"/events", query, &page); err != nil {
					return err
				}
				for _, e := range page.Items {
					// Read permission says nothing about whether an event needs the owner.
					free := e.Transparency == "transparent"
					people := []string{}
					for _, a := range e.Attendees {
						free = free || a.Self && a.ResponseStatus == "declined"
						people = append(people, strings.TrimSpace(a.DisplayName+" <"+a.Email+">"))
					}
					text := "Calendar: " + calendar.Summary + "\nWhen: " + e.Start.text() + " to " + e.End.text() + "\nWhere: " + e.Location + "\nWith: " + strings.Join(people, ", ") + "\n\n" + htmlText(e.Description)
					series := ""
					if e.Series != "" {
						series = calendar.ID + "/" + e.Series
					}
					if err := emit(Item{ID: calendar.ID + "/" + e.ID, Version: e.Updated, Title: e.Summary, URL: e.Link, Author: e.Organizer.Email, At: parseTime(e.Start.text()), Edited: parseTime(e.Updated), Series: series, Ends: parseTime(e.End.text()), WholeDay: e.Start.Date != "", Free: free, Text: text}); err != nil {
						return err
					}
				}
				if page.Next == "" {
					break
				}
				query.Set("pageToken", page.Next)
			}
		}
		if list.Next == "" {
			return nil
		}
		calendars.Set("pageToken", list.Next)
	}
}

func listDrive(ctx context.Context, c *Client, emit func(Item) error) error {
	const api = "https://www.googleapis.com/drive/v3/files"
	query := url.Values{"pageSize": {"1000"}, "orderBy": {"modifiedTime desc"}, "q": {"trashed=false and mimeType!='application/vnd.google-apps.folder'"}, "includeItemsFromAllDrives": {"true"}, "supportsAllDrives": {"true"}, "fields": {"nextPageToken,files(id,name,mimeType,modifiedTime,webViewLink,size,description,owners(displayName,emailAddress))"}}
	for {
		var page struct {
			Files []struct {
				ID, Name, Description, Size string
				MIME                        string    `json:"mimeType"`
				Modified                    time.Time `json:"modifiedTime"`
				Link                        string    `json:"webViewLink"`
				Owners                      []struct{ DisplayName, EmailAddress string }
			}
			Next string `json:"nextPageToken"`
		}
		if err := c.get(ctx, api, query, &page); err != nil {
			return err
		}
		for _, f := range page.Files {
			item := Item{ID: f.ID, Version: f.Modified.String(), Title: f.Name, URL: f.Link, At: f.Modified, Text: f.Description}
			if len(f.Owners) > 0 {
				item.Author = f.Owners[0].DisplayName
			}
			export := map[string]string{"application/vnd.google-apps.document": "text/plain", "application/vnd.google-apps.spreadsheet": "text/csv", "application/vnd.google-apps.presentation": "text/plain"}[f.MIME]
			size, _ := strconv.ParseInt(f.Size, 10, 64)
			address, params, name := api+"/"+f.ID, url.Values{"alt": {"media"}, "supportsAllDrives": {"true"}}, f.Name
			if export != "" {
				address, params, name = address+"/export", url.Values{"mimeType": {export}}, "export.txt"
			}
			if export != "" || size <= maxFile && readable(name) {
				item.Fetch = fetchFile(c, address, params, name)
			}
			if err := emit(item); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		query.Set("pageToken", page.Next)
	}
}

// fetchFile adds the text of a file to an item.
func fetchFile(c *Client, address string, query url.Values, name string) func(context.Context, *Item) error {
	return func(ctx context.Context, item *Item) error {
		r, err := c.raw(ctx, Request{Method: "GET", URL: address, Query: query, Limit: maxFile})
		if err != nil {
			return err
		}
		if !r.Truncated {
			item.Text = strings.TrimSpace(item.Text + "\n\n" + FileText(ctx, name, r.Body))
		}
		return nil
	}
}

func parseTime(text string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05.999-0700", time.DateOnly} {
		if t, err := time.Parse(layout, text); err == nil {
			return t
		}
	}
	return time.Time{}
}

func fileName(address string) string { return path.Base(address) }
