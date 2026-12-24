//go:build sim

package asof

import (
	"errors"
	"strings"
)

// mask is Google's `fields` parameter, with which a caller asks for parts of an
// answer: a,b/c,d(e,f). An empty one means everything.
type mask map[string]mask

func parseMask(text string) (mask, error) {
	m, rest, err := readMask(text)
	if err == nil && rest != "" {
		err = errors.New("unexpected " + rest)
	}
	return m, err
}

func readMask(text string) (mask, string, error) {
	out := mask{}
	for {
		here := out
		for {
			end := strings.IndexAny(text, ",/()")
			if end < 0 {
				end = len(text)
			}
			name := strings.TrimSpace(text[:end])
			if name == "" {
				return nil, "", errors.New("a name is missing in fields")
			}
			if here[name] == nil {
				here[name] = mask{}
			}
			here, text = here[name], text[end:]
			if !strings.HasPrefix(text, "/") {
				break
			}
			text = text[1:]
		}
		if strings.HasPrefix(text, "(") {
			inner, rest, err := readMask(text[1:])
			if err != nil {
				return nil, "", err
			}
			if !strings.HasPrefix(rest, ")") {
				return nil, "", errors.New("a bracket is open in fields")
			}
			for name, each := range inner {
				here[name] = each
			}
			text = rest[1:]
		}
		if !strings.HasPrefix(text, ",") {
			return out, text, nil
		}
		text = text[1:]
	}
}

func (m mask) apply(value any) any {
	if len(m) == 0 {
		return value
	}
	switch value := value.(type) {
	case []any:
		out := make([]any, len(value))
		for i, each := range value {
			out[i] = m.apply(each)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for name, each := range value {
			if inner, wanted := m[name]; wanted {
				out[name] = inner.apply(each)
			} else if inner, wanted := m["*"]; wanted {
				out[name] = inner.apply(each)
			}
		}
		return out
	}
	return value
}
