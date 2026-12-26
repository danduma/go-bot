package accounts

import "testing"

func TestAddressesBelongToOnePart(t *testing.T) {
	for _, test := range []struct{ service, address, part string }{
		{"google", "https://gmail.googleapis.com/gmail/v1/users/me/messages", "mail"},
		{"google", "https://gmail.googleapis.com/upload/gmail/v1/users/me/messages/send", "mail"},
		{"google", "https://www.googleapis.com/calendar/v3/calendars/primary/events", "calendar"},
		{"google", "https://www.googleapis.com/upload/drive/v3/files", "files"},
		{"google", "https://sheets.googleapis.com/v4/spreadsheets/x", "files"},
		{"google", "https://www.googleapis.com/batch/calendar/v3", ""},
		{"google", "https://www.googleapis.com/gmail/%2e%2e/calendar/v3", ""},
		{"microsoft", "https://graph.microsoft.com/v1.0/me/messages/1", "mail"},
		{"microsoft", "https://graph.microsoft.com/v1.0/me/mailFolders('inbox')/messages", "mail"},
		{"microsoft", "https://graph.microsoft.com/v1.0/me/sendMail", "mail"},
		{"microsoft", "https://graph.microsoft.com/v1.0/users/a@b.c/events", "calendar"},
		{"microsoft", "https://graph.microsoft.com/v1.0/ME/CalendarView", "calendar"},
		{"microsoft", "https://graph.microsoft.com/v1.0/me/drive/root/children", "files"},
		{"microsoft", "https://graph.microsoft.com/v1.0/search/query", ""},
		{"microsoft", "https://graph.microsoft.com/v1.0/$batch", ""},
		{"microsoft", "https://graph.microsoft.com/v1.0/me", ""},
	} {
		service, _ := Find(test.service)
		if got := service.PartOf(test.address); got != test.part {
			t.Errorf("%s: %q, want %q", test.address, got, test.part)
		}
	}
}

func TestMicrosoftScopesWithAndWithoutAddress(t *testing.T) {
	service, _ := Find("microsoft")
	g := Grant{Access: "a", Scopes: []string{"https://graph.microsoft.com/Mail.ReadWrite", "Mail.Send", "calendars.read"}}
	for id, want := range map[string][2]bool{"mail": {true, true}, "calendar": {true, false}, "files": {false, false}} {
		if read, write := service.Allows(g, id); read != want[0] || write != want[1] {
			t.Errorf("%s: %v %v", id, read, write)
		}
	}
}
