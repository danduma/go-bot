package connectors

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// decodeMail reads mail as Gmail takes it, with or without padding.
func decodeMail(text string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(text, "=\r\n"))
}

// readableBody shows a request body to the person who has to approve it. Mail
// travels as base64, which nobody can judge, so it is shown decoded.
func readableBody(body []byte) string {
	var value any
	if json.Unmarshal(body, &value) != nil {
		if utf8.Valid(body) {
			return string(body)
		}
		return "Data that is not text."
	}
	mail := []string{}
	var walk func(any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case map[string]any:
			for key, child := range v {
				text, ok := child.(string)
				if key == "raw" && ok {
					data, err := decodeMail(text)
					if err == nil && utf8.Valid(data) {
						mail = append(mail, string(data))
						v[key] = "(shown above)"
						continue
					}
				}
				v[key] = walk(child)
			}
		case []any:
			for i := range v {
				v[i] = walk(v[i])
			}
		}
		return v
	}
	value = walk(value)
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
	return strings.Join(append(mail, strings.TrimSpace(out.String())), "\n\n")
}
