package clientlocale

import "testing"

func TestReminderHasEveryWelcomeLanguage(t *testing.T) {
	seen := map[string]bool{}
	for language := range welcomes {
		text, ok := reminders[language]
		if !ok || text == "" || seen[text] || len([]rune(text)) > 200 {
			t.Errorf("missing, long or duplicate reminder for %s: %q", language, text)
		}
		seen[text] = true
	}
	if len(reminders) != len(welcomes) || Reminder("") != reminders["en"] {
		t.Fatalf("%d reminders, %d welcomes; without a language: %q", len(reminders), len(welcomes), Reminder(""))
	}
}
