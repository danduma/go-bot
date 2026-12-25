//go:build sim

package accounts

import (
	"testing"
	"time"

	"kami/harness/clock"
)

// The pages below answer only a request with these dates.
func TestListingWindowsFollowTheSimulatedClock(t *testing.T) {
	t.Cleanup(clock.Start(time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)))
	google := connect(t, "google", nil, map[string]string{
		"GET www.googleapis.com/calendar/v3/users/me/calendarList?":                                                        `{"items":[{"id":"c","summary":"Work"}]}`,
		"GET www.googleapis.com/calendar/v3/calendars/c/events?|timeMin=2030-09-04T08:00:00Z|timeMax=2032-03-04T08:00:00Z": `{"items":[{"id":"e","summary":"Review","start":{"date":"2031-03-05"}}]}`,
	})
	if items := collect(t, google, "calendar"); len(items) != 1 {
		t.Errorf("Google Calendar: %+v", items)
	}
	microsoft := connect(t, "microsoft", nil, map[string]string{
		"GET graph.microsoft.com/v1.0/me/mailFolders/junkemail":                                                             `{"id":"junk"}`,
		"GET graph.microsoft.com/v1.0/me/mailFolders/deleteditems":                                                          `{"id":"bin"}`,
		"GET graph.microsoft.com/v1.0/me/messages?|receivedDateTime ge 2030-03-04T08:00:00Z":                                `{"value":[{"id":"a","subject":"Hello","parentFolderId":"in"}]}`,
		"GET graph.microsoft.com/v1.0/me/messages/a?":                                                                       `{"body":{"content":"Hi"}}`,
		"GET graph.microsoft.com/v1.0/me/calendarView?|startDateTime=2030-09-04T08:00:00Z|endDateTime=2032-03-04T08:00:00Z": `{"value":[{"id":"e","subject":"Review"}]}`,
	})
	for _, source := range []string{"mail", "calendar"} {
		if items := collect(t, microsoft, source); len(items) != 1 {
			t.Errorf("Microsoft %s: %+v", source, items)
		}
	}
}

func TestCalendarWindowsSurvivePagination(t *testing.T) {
	t.Cleanup(clock.Start(time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)))
	for _, test := range []struct {
		service string
		pages   map[string]string
	}{
		{"google", map[string]string{
			"GET www.googleapis.com/calendar/v3/users/me/calendarList?":                                                                       `{"items":[{"id":"c"}]}`,
			"GET www.googleapis.com/calendar/v3/calendars/c/events?|timeMin=2030-09-04T08:00:00Z|timeMax=2032-03-04T08:00:00Z":                `{"items":[{"id":"one"}],"nextPageToken":"next"}`,
			"GET www.googleapis.com/calendar/v3/calendars/c/events?|timeMin=2030-09-04T08:00:00Z|timeMax=2032-03-04T08:00:00Z|pageToken=next": `{"items":[{"id":"two"}]}`,
		}},
		{"microsoft", map[string]string{
			"GET graph.microsoft.com/v1.0/me/calendarView?|startDateTime=2030-09-04T08:00:00Z|endDateTime=2032-03-04T08:00:00Z":                 `{"value":[{"id":"one"}],"@odata.nextLink":"https://graph.microsoft.com/v1.0/me/calendarView?startDateTime=2030-09-04T08:00:00Z&endDateTime=2032-03-04T08:00:00Z&$skiptoken=next"}`,
			"GET graph.microsoft.com/v1.0/me/calendarView?|startDateTime=2030-09-04T08:00:00Z|endDateTime=2032-03-04T08:00:00Z|$skiptoken=next": `{"value":[{"id":"two"}]}`,
		}},
	} {
		t.Run(test.service, func(t *testing.T) {
			items := collect(t, connect(t, test.service, nil, test.pages), "calendar")
			if len(items) != 2 {
				t.Fatalf("got %d items, want both calendar pages", len(items))
			}
		})
	}
}
