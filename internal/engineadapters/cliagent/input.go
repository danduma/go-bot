package cliagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/internal/cliagents/driver"
	"kami/internal/durablefs"
)

func renderText(in enginebridge.Input) string {
	var text strings.Builder
	text.WriteString("New external conversation messages:\n")
	for _, o := range in.Observations {
		label := o.SourceRef
		if o.At != "" {
			label += " at " + o.At
		}
		author, _ := json.Marshal(o.Author)
		fmt.Fprintf(&text, "\n[%s] Author: %s\n", label, author)
		if len(o.Mentions) > 0 {
			mentions, _ := json.Marshal(o.Mentions)
			fmt.Fprintf(&text, "Mentions: %s\n", mentions)
		}
		if len(o.Content) == 0 {
			text.WriteString("[Message content already present in this session.]\n")
		}
		for _, b := range o.Content {
			switch b.Type {
			case "text":
				text.WriteString(b.Text)
				text.WriteByte('\n')
			case "image", "file":
				if b.Resource != nil {
					fmt.Fprintf(&text, "[Attached: %s]\n", b.Resource.Name)
				}
			}
		}
	}
	return text.String()
}

// sourceOf is where a message is from, as its sender names it.
func sourceOf(in enginebridge.Input) string {
	if len(in.Observations) == 0 {
		return ""
	}
	return in.Observations[0].SourceRef
}

func (s *session) encode(ctx context.Context, in enginebridge.Input) (driver.Message, error) {
	m := driver.Message{ID: uuid.NewString(), Text: renderText(in)}
	if len(m.Text) > 2<<20 {
		return m, enginebridge.NewError("input_too_large", "new observations exceed 2 MiB")
	}
	for _, o := range in.Observations {
		for _, b := range o.Content {
			switch b.Type {
			case "text":
				continue
			case "image", "file":
			default:
				return m, enginebridge.NewError("unsupported", "unsupported observation content")
			}
			if b.Resource == nil {
				return m, enginebridge.NewError("invalid_input", "resource reference is missing")
			}
			if s.engine.Resource == nil {
				return m, enginebridge.NewError("unsupported", "resource store is unavailable")
			}
			resource, err := s.engine.Resource(ctx, *b.Resource)
			if err != nil {
				return m, err
			}
			if err = durablefs.EnsureDirectory(filepath.Join(s.folder(), "files")); err != nil {
				_ = resource.Reader.Close()
				return m, err
			}
			name := uuid.NewString() + "-" + filepath.Base(b.Resource.Name)
			path := s.resourcePath(name)
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				_ = resource.Reader.Close()
				return m, err
			}
			_, err = io.Copy(f, resource.Reader)
			if err == nil {
				err = f.Sync()
			}
			closeErr := f.Close()
			readErr := resource.Reader.Close()
			if err == nil {
				err = closeErr
			}
			if err == nil {
				err = readErr
			}
			if err != nil {
				_ = os.Remove(path)
				return m, err
			}
			if err = durablefs.SyncDirectory(filepath.Dir(path)); err != nil {
				return m, err
			}
			m.Text += fmt.Sprintf("[Attached path: %s]\n", path)
			if b.Type == "image" {
				m.Images = append(m.Images, path)
			} else {
				m.Files = append(m.Files, path)
			}
		}
	}
	return m, nil
}
func inputAnswer(a enginebridge.InteractionAnswer) enginebridge.Input {
	data, _ := json.Marshal(a)
	return enginebridge.Input{Observations: []enginebridge.Observation{{SourceRef: "question:" + a.ID, Author: enginebridge.Author{Kind: "user", Label: "Kami"}, Content: []enginebridge.ContentBlock{{Type: "text", Text: string(data)}}}}}
}
