package accounts

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCalendarNewsMetadata(t *testing.T) {
	const edited = "2026-12-24T12:34:56.123Z"
	for _, test := range []struct {
		service, series string
		pages           map[string]string
	}{
		{"google", "work/weekly", map[string]string{
			"GET www.googleapis.com/calendar/v3/users/me/calendarList?": `{"items":[{"id":"work"}]}`,
			"GET www.googleapis.com/calendar/v3/calendars/work/events?": `{"items":[{"id":"one","updated":"` + edited + `","recurringEventId":"weekly","start":{"dateTime":"2027-01-01T10:00:00Z"}},{"id":"two","updated":"` + edited + `","recurringEventId":"weekly","start":{"dateTime":"2027-01-08T10:00:00Z"}},{"id":"single"}]}`,
		}},
		{"microsoft", "weekly", map[string]string{
			"GET graph.microsoft.com/v1.0/me/calendarView?|lastModifiedDateTime|seriesMasterId": `{"value":[{"id":"one","lastModifiedDateTime":"` + edited + `","seriesMasterId":"weekly","start":{"dateTime":"2027-01-01T10:00:00Z"}},{"id":"two","lastModifiedDateTime":"` + edited + `","seriesMasterId":"weekly","start":{"dateTime":"2027-01-08T10:00:00Z"}},{"id":"single"}]}`,
		}},
	} {
		t.Run(test.service, func(t *testing.T) {
			items := collect(t, connect(t, test.service, nil, test.pages), "calendar")
			if len(items) != 3 {
				t.Fatalf("got %d items, want 3", len(items))
			}
			for _, item := range items[:2] {
				if !item.Edited.Equal(parseTime(edited)) || item.Series != test.series {
					t.Errorf("news metadata: %+v", item)
				}
			}
			if items[0].At.Equal(items[1].At) || items[0].ID == items[1].ID {
				t.Fatal("series occurrences lost their own identity or start time")
			}
			if !items[2].Edited.IsZero() || items[2].Series != "" {
				t.Errorf("optional metadata: %+v", items[2])
			}
		})
	}
}

func TestGoogleSeriesBelongsToItsCalendar(t *testing.T) {
	client := connect(t, "google", nil, map[string]string{
		"GET www.googleapis.com/calendar/v3/users/me/calendarList?": `{"items":[{"id":"a"},{"id":"b"}]}`,
		"GET www.googleapis.com/calendar/v3/calendars/a/events?":    `{"items":[{"id":"one","recurringEventId":"weekly"}]}`,
		"GET www.googleapis.com/calendar/v3/calendars/b/events?":    `{"items":[{"id":"one","recurringEventId":"weekly"}]}`,
	})
	items := collect(t, client, "calendar")
	if len(items) != 2 || items[0].Series != "a/weekly" || items[1].Series != "b/weekly" {
		t.Fatalf("series from different calendars merged: %+v", items)
	}
}

func TestGmailUndatedNews(t *testing.T) {
	for _, test := range []struct {
		date string
		want time.Time
	}{
		{"", time.Time{}},
		{"invalid", time.Time{}},
		{"0", time.UnixMilli(0)},
		{"1798113600000", time.UnixMilli(1798113600000)},
	} {
		t.Run(test.date, func(t *testing.T) {
			client := connect(t, "google", nil, map[string]string{
				"GET gmail.googleapis.com/gmail/v1/users/me/messages?":     `{"messages":[{"id":"one"}]}`,
				"GET gmail.googleapis.com/gmail/v1/users/me/messages/one?": fmt.Sprintf(`{"internalDate":%q}`, test.date),
			})
			items := collect(t, client, "mail")
			if len(items) != 1 || !items[0].At.Equal(test.want) {
				t.Fatalf("got %+v, want date %v", items, test.want)
			}
		})
	}
}

func TestGmailFullListingUses500MessagePages(t *testing.T) {
	client := connect(t, "google", nil, nil)
	requests := 0
	client.Transport = handler(func(w http.ResponseWriter, r *http.Request) {
		requests++
		query := r.URL.Query()
		if r.URL.Path != "/gmail/v1/users/me/messages" || query.Get("maxResults") != "500" || query.Get("q") != "newer_than:1y -in:spam -in:trash" {
			t.Fatalf("unexpected listing request: %s", r.URL)
		}
		page := 0
		if token := query.Get("pageToken"); token != "" {
			var err error
			page, err = strconv.Atoi(token)
			if err != nil || page < 1 || page > 9 {
				t.Fatalf("invalid page token %q", token)
			}
		}
		if requests != page+1 {
			t.Fatalf("page %d requested out of order (request %d)", page, requests)
		}
		_, _ = io.WriteString(w, `{"messages":[`)
		for i := 0; i < 500; i++ {
			if i > 0 {
				_, _ = io.WriteString(w, ",")
			}
			_, _ = fmt.Fprintf(w, `{"id":"m%d"}`, page*500+i)
		}
		_, _ = io.WriteString(w, `]`)
		if page < 9 {
			_, _ = fmt.Fprintf(w, `,"nextPageToken":"%d"`, page+1)
		}
		_, _ = io.WriteString(w, `}`)
	})
	count := 0
	err := listGmail(t.Context(), client, func(item Item) error {
		if item.ID != fmt.Sprintf("m%d", count) || item.Fetch == nil {
			t.Fatalf("item %d: %+v", count, item)
		}
		count++
		return nil
	})
	if err != nil || count != 5000 || requests != 10 {
		t.Fatalf("got %d items / %d requests / %v", count, requests, err)
	}
}

// An item limit belongs to the connector. The provider must return its error
// unchanged, so a truncated calendar cannot be mistaken for a complete one.
func TestNewsListingsPaginationAndItemLimit(t *testing.T) {
	for _, test := range []struct {
		service, source string
		pages           map[string]string
	}{
		{"google", "mail", map[string]string{
			"GET gmail.googleapis.com/gmail/v1/users/me/messages?":                `{"messages":[{"id":"one"}],"nextPageToken":"next"}`,
			"GET gmail.googleapis.com/gmail/v1/users/me/messages?|pageToken=next": `{"messages":[{"id":"two"},{"id":"three"}]}`,
		}},
		{"google", "calendar", map[string]string{
			"GET www.googleapis.com/calendar/v3/users/me/calendarList?":                                                 `{"items":[{"id":"a"}],"nextPageToken":"calendars"}`,
			"GET www.googleapis.com/calendar/v3/users/me/calendarList?|pageToken=calendars":                             `{"items":[{"id":"b"}]}`,
			"GET www.googleapis.com/calendar/v3/calendars/a/events?|maxResults=2500|singleEvents=true":                  `{"items":[{"id":"one"}],"nextPageToken":"events"}`,
			"GET www.googleapis.com/calendar/v3/calendars/a/events?|maxResults=2500|singleEvents=true|pageToken=events": `{"items":[{"id":"two"}]}`,
			"GET www.googleapis.com/calendar/v3/calendars/b/events?":                                                    `{"items":[{"id":"three"}]}`,
		}},
		{"microsoft", "mail", map[string]string{
			"GET graph.microsoft.com/v1.0/me/mailFolders/junkemail":    `{"id":"junk"}`,
			"GET graph.microsoft.com/v1.0/me/mailFolders/deleteditems": `{"id":"bin"}`,
			"GET graph.microsoft.com/v1.0/me/messages?|$top=500":       `{"value":[{"id":"one"},{"id":"spam","parentFolderId":"junk"},{"id":"trash","parentFolderId":"bin"}],"@odata.nextLink":"https://graph.microsoft.com/v1.0/me/messages?$skip=1"}`,
			"GET graph.microsoft.com/v1.0/me/messages?$skip=1":         `{"value":[{"id":"two"},{"id":"three"}]}`,
		}},
		{"microsoft", "calendar", map[string]string{
			"GET graph.microsoft.com/v1.0/me/calendarView?|$top=500": `{"value":[{"id":"one"}],"@odata.nextLink":"https://graph.microsoft.com/v1.0/me/calendarView?$skip=1"}`,
			"GET graph.microsoft.com/v1.0/me/calendarView?$skip=1":   `{"value":[{"id":"two"},{"id":"three"}]}`,
		}},
	} {
		for _, stopAt := range []int{0, 1, 2} {
			t.Run(fmt.Sprintf("%s/%s/stopAt=%d", test.service, test.source, stopAt), func(t *testing.T) {
				client := connect(t, test.service, nil, test.pages)
				limit := errors.New("fixture item limit")
				var ids []string
				for _, source := range client.Service.Sources {
					if source.ID != test.source {
						continue
					}
					err := source.List(t.Context(), client, func(item Item) error {
						ids = append(ids, item.ID)
						if stopAt > 0 && len(ids) == stopAt {
							return limit
						}
						if len(ids) > 3 {
							return errors.New("listing repeated a page")
						}
						return nil
					})
					if stopAt > 0 {
						if err != limit || len(ids) != stopAt {
							t.Fatalf("limit: %v, items %v", err, ids)
						}
					} else if err != nil || len(ids) != 3 || !strings.HasSuffix(ids[0], "one") || !strings.HasSuffix(ids[1], "two") || !strings.HasSuffix(ids[2], "three") {
						t.Fatalf("complete listing: %v, items %v", err, ids)
					}
				}
			})
		}
	}
}
