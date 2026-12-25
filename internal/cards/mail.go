package cards

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"unicode/utf8"
)

// ErrAddress: the owner's edit has a recipient that is not a mail address, or none.
var ErrAddress = errors.New("invalid_address")

// Headers that a draft shows, or that say nothing the owner has to know. A mail
// with any other header, such as Reply-To, is not shown as a draft.
var mailHeaders = []string{"From", "To", "Cc", "Bcc", "Subject", "Date", "Message-Id", "In-Reply-To", "References"}

var contentHeaders = []string{"Mime-Version", "Content-Type", "Content-Transfer-Encoding"}

type mailFile struct {
	header textproto.MIMEHeader
	data   []byte // Still encoded, as header says.
}

type parsedMail struct {
	header mail.Header
	draft  Draft
	files  []mailFile
	mixed  bool
}

// ReadMail returns what the owner sees of an RFC 822 message, without ID and Hash.
// It reports false when a draft card would not show everything that goes out. Such
// a message needs the ordinary approval card, which shows the exact request.
func ReadMail(raw []byte) (Draft, bool) {
	parsed, ok := parseMail(raw)
	return parsed.draft, ok
}

// EditMail returns raw with the text the owner sent. Attachments, the sender and the
// thread stay. Without a change it is raw itself.
func EditMail(raw []byte, text DraftText) ([]byte, error) {
	parsed, ok := parseMail(raw)
	if !ok {
		return nil, errors.New("this mail cannot be edited as a draft")
	}
	if text == parsed.draft.DraftText {
		return raw, nil
	}
	header := parsed.header
	for _, field := range []struct{ name, value string }{{"To", text.To}, {"Cc", text.Cc}, {"Bcc", text.Bcc}} {
		if strings.TrimSpace(field.value) == "" && field.name != "To" {
			delete(header, field.name)
			continue
		}
		list, err := mail.ParseAddressList(field.value)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrAddress, field.name, err)
		}
		encoded := make([]string, len(list))
		for i, address := range list {
			encoded[i] = address.String()
		}
		header[field.name] = []string{strings.Join(encoded, ",\r\n ")}
	}
	delete(header, "Subject")
	if subject := strings.Join(strings.Fields(text.Subject), " "); subject != "" {
		header["Subject"] = []string{mime.QEncoding.Encode("utf-8", subject)}
	}
	if ids := header.Get("References"); ids != "" {
		header["References"] = []string{strings.Join(strings.Fields(ids), "\r\n ")}
	}

	var out bytes.Buffer
	for _, name := range mailHeaders {
		if value := header.Get(name); value != "" {
			fmt.Fprintf(&out, "%s: %s\r\n", name, value)
		}
	}
	out.WriteString("Mime-Version: 1.0\r\n")
	content := textproto.MIMEHeader{"Content-Type": {"text/plain; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}}
	if !parsed.mixed {
		fmt.Fprintf(&out, "Content-Type: %s\r\nContent-Transfer-Encoding: %s\r\n\r\n", content.Get("Content-Type"), content.Get("Content-Transfer-Encoding"))
		err := writeText(&out, text.Body)
		return out.Bytes(), err
	}
	parts := multipart.NewWriter(&out)
	fmt.Fprintf(&out, "Content-Type: %s\r\n\r\n", mime.FormatMediaType("multipart/mixed", map[string]string{"boundary": parts.Boundary()}))
	part, err := parts.CreatePart(content)
	if err != nil {
		return nil, err
	}
	if err := writeText(part, text.Body); err != nil {
		return nil, err
	}
	for _, file := range parsed.files {
		part, err := parts.CreatePart(file.header)
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(file.data); err != nil {
			return nil, err
		}
	}
	if err := parts.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeText(out io.Writer, text string) error {
	writer := quotedprintable.NewWriter(out)
	if _, err := io.WriteString(writer, text); err != nil {
		return err
	}
	return writer.Close()
}

func parseMail(raw []byte) (parsedMail, bool) {
	message, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return parsedMail{}, false
	}
	parsed := parsedMail{header: message.Header}
	known := map[string]bool{}
	for _, name := range append(contentHeaders, mailHeaders...) {
		known[name] = true
	}
	for name, values := range message.Header {
		if !known[name] || len(values) != 1 {
			return parsedMail{}, false
		}
	}
	draft := &parsed.draft
	for _, field := range []struct {
		name string
		into *string
	}{{"From", &draft.Account}, {"To", &draft.To}, {"Cc", &draft.Cc}, {"Bcc", &draft.Bcc}} {
		if value := message.Header.Get(field.name); value != "" {
			list, err := mail.ParseAddressList(value)
			if err != nil {
				return parsedMail{}, false
			}
			*field.into = readable(list)
		}
	}
	if draft.Subject, err = new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject")); err != nil || draft.To == "" {
		return parsedMail{}, false
	}

	body, err := io.ReadAll(message.Body)
	if err != nil {
		return parsedMail{}, false
	}
	kind, parameters, err := mediaType(message.Header.Get("Content-Type"))
	if err != nil {
		return parsedMail{}, false
	}
	ok := true
	if kind == "multipart/mixed" {
		parsed.mixed = true
		ok = parsed.readParts(multipart.NewReader(bytes.NewReader(body), parameters["boundary"]))
	} else {
		draft.Body, ok = readText(textproto.MIMEHeader(message.Header), body)
	}
	for _, text := range []string{draft.Account, draft.To, draft.Cc, draft.Bcc, draft.Subject, draft.Body} {
		ok = ok && utf8.ValidString(text)
	}
	if !ok {
		return parsedMail{}, false
	}
	return parsed, true
}

// readParts accepts one text followed by files with a name.
func (p *parsedMail) readParts(parts *multipart.Reader) bool {
	for first := true; ; first = false {
		part, err := parts.NextRawPart()
		if errors.Is(err, io.EOF) {
			return !first
		}
		if err != nil {
			return false
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return false
		}
		name := part.FileName()
		if first {
			var ok bool
			if p.draft.Body, ok = readText(part.Header, data); !ok || name != "" {
				return false
			}
			continue
		}
		if decoded, err := new(mime.WordDecoder).DecodeHeader(name); err == nil {
			name = decoded
		}
		if name == "" {
			return false
		}
		p.draft.Attachments = append(p.draft.Attachments, name)
		p.files = append(p.files, mailFile{part.Header, data})
	}
}

func readText(header textproto.MIMEHeader, data []byte) (string, bool) {
	kind, parameters, err := mediaType(header.Get("Content-Type"))
	if err != nil || kind != "text/plain" {
		return "", false
	}
	switch strings.ToLower(parameters["charset"]) {
	case "", "utf-8", "us-ascii":
	default:
		return "", false
	}
	switch strings.ToLower(header.Get("Content-Transfer-Encoding")) {
	case "", "7bit", "8bit", "binary":
	case "base64":
		data, err = io.ReadAll(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(data)))
	case "quoted-printable":
		data, err = io.ReadAll(quotedprintable.NewReader(bytes.NewReader(data)))
	default:
		return "", false
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n"), err == nil
}

func mediaType(value string) (string, map[string]string, error) {
	if value == "" {
		return "text/plain", nil, nil
	}
	return mime.ParseMediaType(value)
}

// readable writes addresses as a person does. mail.ParseAddressList reads it back.
func readable(list []*mail.Address) string {
	out := make([]string, len(list))
	for i, address := range list {
		out[i] = (&mail.Address{Address: address.Address}).String()
		if address.Name == "" {
			out[i] = strings.Trim(out[i], "<>")
			continue
		}
		name := address.Name
		if strings.ContainsAny(name, `()<>[]:;@\,."`) {
			name = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
		}
		out[i] = name + " " + out[i]
	}
	return strings.Join(out, ", ")
}
