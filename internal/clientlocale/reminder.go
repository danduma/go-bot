package clientlocale

import (
	_ "embed"
	"encoding/json"
)

//go:embed reminder.json
var reminderJSON []byte

var reminders = func() map[string]string {
	var values map[string]string
	if err := json.Unmarshal(reminderJSON, &values); err != nil {
		panic(err)
	}
	return values
}()

// Reminder is the one notice for an owner who has not used Kami yet.
func Reminder(language string) string {
	if value, ok := reminders[language]; ok {
		return value
	}
	return reminders["en"]
}
