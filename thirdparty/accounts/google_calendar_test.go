package accounts

import (
	"fmt"
	"testing"
)

func TestCalendarReadPermissionDoesNotMeanFree(t *testing.T) {
	for _, role := range []string{"owner", "writer", "reader", "freeBusyReader"} {
		for _, test := range []struct {
			name, transparency, response string
			free                         bool
		}{
			{"accepted busy", "opaque", "accepted", false},
			{"default busy", "", "", false},
			{"transparent", "transparent", "accepted", true},
			{"declined", "opaque", "declined", true},
		} {
			t.Run(role+"/"+test.name, func(t *testing.T) {
				client := connect(t, "google", nil, map[string]string{
					"GET www.googleapis.com/calendar/v3/users/me/calendarList?":   fmt.Sprintf(`{"items":[{"id":"shared","accessRole":%q}]}`, role),
					"GET www.googleapis.com/calendar/v3/calendars/shared/events?": fmt.Sprintf(`{"items":[{"id":"meeting","transparency":%q,"start":{"dateTime":"2027-03-14T10:00:00Z"},"end":{"dateTime":"2027-03-14T11:00:00Z"},"attendees":[{"self":true,"responseStatus":%q}]}]}`, test.transparency, test.response),
				})
				items := collect(t, client, "calendar")
				if len(items) != 1 || items[0].Free != test.free {
					t.Fatalf("got %+v, want free=%t", items, test.free)
				}
			})
		}
	}
}
