package accounts

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// maxFile bounds a file that is fetched for its text.
const maxFile = 20 << 20

var blocks = map[string]bool{"p": true, "br": true, "div": true, "tr": true, "li": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "table": true, "ul": true, "ol": true, "pre": true, "blockquote": true}
var manyLines = regexp.MustCompile(`[ \t\x{00a0}\x{200c}]*\n\s*\n\s*`)

// htmlText returns the visible text of a page.
func htmlText(source string) string {
	z := html.NewTokenizer(strings.NewReader(source))
	var out strings.Builder
	hidden := ""
	for {
		switch z.Next() {
		case html.ErrorToken:
			return tidy(out.String())
		case html.TextToken:
			if hidden == "" {
				out.WriteString(html.UnescapeString(string(z.Raw())))
			}
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			token := z.Token()
			if token.Data == "script" || token.Data == "style" || token.Data == "head" {
				if token.Type == html.StartTagToken && hidden == "" {
					hidden = token.Data
				} else if token.Type == html.EndTagToken && hidden == token.Data {
					hidden = ""
				}
			}
			if blocks[token.Data] {
				out.WriteByte('\n')
			} else if token.Data == "td" || token.Data == "th" {
				out.WriteByte('\t')
			}
		}
	}
}

func tidy(text string) string {
	return strings.TrimSpace(manyLines.ReplaceAllString(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n"))
}

// readable says whether FileText can do something with a file of this name.
func readable(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".md", ".markdown", ".csv", ".tsv", ".json", ".yaml", ".yml", ".xml", ".html", ".htm", ".log", ".tex", ".org", ".rst", ".ics", ".eml", ".srt", ".vtt", ".docx", ".xlsx", ".pptx", ".odt", ".odp", ".ods", ".pdf":
		return true
	}
	return false
}

// FileText extracts the words of common document formats. Other files and
// damaged ones give no text.
func FileText(ctx context.Context, name string, data []byte) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".docx":
		return archiveText(data, "word/document.xml", "word/footnotes.xml", "word/comments.xml")
	case ".pptx":
		return archiveText(data, "ppt/slides/slide", "ppt/notesSlides/notesSlide")
	case ".xlsx":
		return archiveText(data, "xl/sharedStrings.xml", "xl/worksheets/sheet")
	case ".odt", ".odp", ".ods":
		return archiveText(data, "content.xml")
	case ".pdf":
		return pdfText(ctx, data)
	case ".html", ".htm":
		return htmlText(string(data))
	}
	if !readable(name) || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return ""
	}
	return tidy(string(data))
}

// archiveText reads the text nodes of the XML parts whose names start with one
// of prefixes.
func archiveText(data []byte, prefixes ...string) string {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ""
	}
	var out strings.Builder
	left := int64(64 << 20) // of unpacked XML
	for _, prefix := range prefixes {
		files := []*zip.File{}
		for _, file := range archive.File {
			if strings.HasPrefix(file.Name, prefix) && strings.HasSuffix(file.Name, ".xml") {
				files = append(files, file)
			}
		}
		// slide2 comes before slide10.
		sort.Slice(files, func(i, j int) bool {
			a, b := files[i].Name, files[j].Name
			if len(a) != len(b) {
				return len(a) < len(b)
			}
			return a < b
		})
		for _, file := range files {
			r, err := file.Open()
			if err != nil {
				continue
			}
			limited := &io.LimitedReader{R: r, N: left}
			xmlText(limited, &out)
			left = limited.N
			_ = r.Close()
			out.WriteByte('\n')
		}
	}
	return tidy(out.String())
}

func xmlText(r io.Reader, out *strings.Builder) {
	d := xml.NewDecoder(r)
	stack := []string{}
	shared := false
	for {
		token, err := d.RawToken()
		if err != nil {
			return
		}
		switch t := token.(type) {
		case xml.StartElement:
			stack = append(stack, t.Name.Local)
			if t.Name.Local == "c" {
				shared = false
				for _, a := range t.Attr {
					// A cell of type s holds an index into the shared strings.
					shared = shared || a.Name.Local == "t" && a.Value == "s"
				}
			}
			if t.Name.Local == "tab" {
				out.WriteByte('\t')
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			switch t.Name.Local {
			case "p", "h", "row", "br", "si", "table-row":
				out.WriteByte('\n')
			case "c", "tc", "table-cell":
				out.WriteByte('\t')
			}
		case xml.CharData:
			if len(stack) == 0 || strings.TrimSpace(string(t)) == "" && stack[len(stack)-1] != "t" {
				continue
			}
			if top := stack[len(stack)-1]; top == "f" || top == "v" && shared || top == "instrText" {
				continue
			}
			out.Write(t)
		}
	}
}

func pdfText(ctx context.Context, data []byte) string {
	program, err := exec.LookPath("pdftotext")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, program, "-q", "-enc", "UTF-8", "-l", "300", "-", "-")
	command.Stdin = bytes.NewReader(data)
	// The program parses untrusted files and needs none of the Host's secrets.
	command.Env = []string{"PATH=/usr/bin:/bin"}
	out := &bounded{limit: 4 << 20}
	command.Stdout = out
	if command.Run() != nil && out.Len() == 0 {
		return ""
	}
	return tidy(strings.ToValidUTF8(out.String(), ""))
}

type bounded struct {
	bytes.Buffer
	limit int
}

func (b *bounded) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
