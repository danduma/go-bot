package cards

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func message(lines ...string) []byte { return []byte(strings.Join(lines, "\r\n")) }

var plainMail = message(
	"From: Me <me@example.com>",
	"To: =?utf-8?q?L=C3=B3pez=2C_Ana?= <ana@example.com>, bo@example.com",
	"Cc: cy@example.com",
	"Subject: =?utf-8?q?Caf=C3=A9_on_Friday?=",
	"In-Reply-To: <1@example.com>",
	"References: <0@example.com> <1@example.com>",
	"Content-Type: text/plain; charset=utf-8",
	"Content-Transfer-Encoding: base64",
	"",
	"U2VlIHlvdSBhdCA5LgpBbmE/",
)

var mailWithFile = message(
	"To: ana@example.com",
	"Subject: Map",
	`Content-Type: multipart/mixed; boundary="xyz"`,
	"",
	"--xyz",
	"Content-Type: text/plain",
	"",
	"Here it is.",
	"--xyz",
	"Content-Type: application/pdf",
	"Content-Transfer-Encoding: base64",
	`Content-Disposition: attachment; filename="map.pdf"`,
	"",
	"JVBERg==",
	"--xyz--",
	"",
)

func TestAMailBecomesTheDraftThatTheOwnerSees(t *testing.T) {
	got, ok := ReadMail(plainMail)
	want := Draft{Account: "Me <me@example.com>", DraftText: DraftText{
		To: `"López, Ana" <ana@example.com>, bo@example.com`, Cc: "cy@example.com", Subject: "Café on Friday", Body: "See you at 9.\nAna?"}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("draft: %+v, %v", got, ok)
	}
	got, ok = ReadMail(mailWithFile)
	want = Draft{DraftText: DraftText{To: "ana@example.com", Subject: "Map", Body: "Here it is."}, Attachments: []string{"map.pdf"}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("draft with a file: %+v, %v", got, ok)
	}
}

// Send is the approval, so a mail with something the draft card cannot show keeps
// the ordinary approval card, which shows the exact request.
func TestAMailWithHiddenPartsIsNotADraft(t *testing.T) {
	with := func(old, new string) []byte { return []byte(strings.Replace(string(mailWithFile), old, new, 1)) }
	for name, raw := range map[string][]byte{
		"not a mail":           []byte("Hello"),
		"nobody to send it to": with("To: ana@example.com\r\n", ""),
		"replies elsewhere":    with("Subject: Map", "Subject: Map\r\nReply-To: other@example.com"),
		"a second To":          with("Subject: Map", "Subject: Map\r\nTo: other@example.com"),
		"web text":             with("Content-Type: text/plain", "Content-Type: text/html"),
		"a part without name":  with("Content-Disposition: attachment; filename=\"map.pdf\"\r\n", ""),
		"another charset":      with("Content-Type: text/plain", "Content-Type: text/plain; charset=utf-7"),
		"cut off":              with("--xyz--\r\n", ""),
	} {
		if draft, ok := ReadMail(raw); ok {
			t.Errorf("%s: %+v", name, draft)
		}
	}
}

func TestAnUneditedMailGoesOutAsItWasSaved(t *testing.T) {
	for _, raw := range [][]byte{plainMail, mailWithFile} {
		draft, _ := ReadMail(raw)
		if out, err := EditMail(raw, draft.DraftText); err != nil || string(out) != string(raw) {
			t.Fatalf("changed: %s, %v", out, err)
		}
	}
}

func TestAnEditedMailSaysExactlyWhatTheOwnerWrote(t *testing.T) {
	for _, raw := range [][]byte{plainMail, mailWithFile} {
		want, _ := ReadMail(raw)
		want.DraftText = DraftText{To: `"Núñez, Eva" <eva@example.com>, bo@example.com`, Bcc: "di@example.com", Subject: "Té el sábado",
			Body: "Nos vemos a las 10.\n--xyz\n.\n" + strings.Repeat("Una línea larga. ", 100) + "\n"}
		out, err := EditMail(raw, want.DraftText)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := ReadMail(out); !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v, from\n%s", got, want, out)
		}
		for _, line := range strings.Split(string(out), "\r\n") {
			if len(line) > 998 {
				t.Fatalf("a line of %d characters", len(line))
			}
		}
	}
	// It stays in its thread, and the file is the same.
	draft, _ := ReadMail(plainMail)
	draft.Body = "Later."
	out, _ := EditMail(plainMail, draft.DraftText)
	if !strings.Contains(string(out), "In-Reply-To: <1@example.com>\r\n") || !strings.Contains(string(out), "<0@example.com>\r\n <1@example.com>\r\n") {
		t.Fatalf("thread lost:\n%s", out)
	}
	draft, _ = ReadMail(mailWithFile)
	draft.Body = "Later."
	if out, _ = EditMail(mailWithFile, draft.DraftText); !strings.Contains(string(out), "JVBERg==") {
		t.Fatalf("file lost:\n%s", out)
	}
}

func TestAnEditCannotAddHeadersOrLoseTheAddress(t *testing.T) {
	draft, _ := ReadMail(plainMail)
	text := draft.DraftText
	text.Subject = "Hi\r\nBcc: evil@example.com"
	out, err := EditMail(plainMail, text)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadMail(out); !ok || got.Bcc != "" || got.Subject != "Hi Bcc: evil@example.com" {
		t.Fatalf("subject: %+v", got)
	}
	for _, to := range []string{"", " ", "Ana", "ana@example.com\r\nX: y"} {
		text = draft.DraftText
		text.To = to
		if _, err := EditMail(plainMail, text); !errors.Is(err, ErrAddress) {
			t.Errorf("%q: %v", to, err)
		}
	}
}
