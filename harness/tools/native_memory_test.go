package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/harness/memory"
)

func memoryTool(t *testing.T) (NativeMemory, func(string) string, *int) {
	t.Helper()
	folder := memory.NewFolder(filepath.Join(t.TempDir(), "memory"))
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	changes := 0
	tool := NativeMemory{Folder: folder, Changed: func(context.Context) { changes++ },
		Source: func(context.Context) memory.Source {
			return memory.Source{By: "kami/m", Resource: "kami-session:x#3", Title: "Main chat"}
		}}
	return tool, func(arguments string) string {
		t.Helper()
		if err := tool.Validate(json.RawMessage(arguments)); err != nil {
			t.Fatal(arguments, err)
		}
		out, err := tool.Execute(t.Context(), json.RawMessage(arguments))
		if err != nil {
			t.Fatal(arguments, err)
		}
		return out
	}, &changes
}

func TestMemoryToolKeepsFindsMovesAndForgets(t *testing.T) {
	tool, call, changes := memoryTool(t)
	var saved struct {
		Path      string
		Clashes   []memory.Clash
		SameTitle []string
	}
	decode := func(out string) {
		t.Helper()
		saved.Clashes, saved.SameTitle = nil, nil
		if err := json.Unmarshal([]byte(out), &saved); err != nil {
			t.Fatal(out, err)
		}
	}
	decode(call(`{"action":"save","type":"Commitment","title":"Lisbon trip","body":"Flight TP1022. Hotel Avenida.","starts":"2027-03-12","ends":"2027-03-16","kind":"away"}`))
	trip := saved.Path
	decode(call(`{"action":"save","type":"Commitment","title":"Client meeting","body":"At noon.","starts":"2027-03-15","kind":"meeting"}`))
	if len(saved.Clashes) != 1 || saved.Clashes[0].B != trip {
		t.Errorf("clashes: %+v", saved)
	}
	call(`{"action":"save","place":"topics/work","title":"Hotel list","body":"Hotel Avenida is closed on Mondays."}`)
	decode(call(`{"action":"save","place":"people","title":"Lisbon trip","body":"A band."}`))
	if len(saved.SameTitle) != 1 || saved.SameTitle[0] != trip {
		t.Errorf("same title: %+v", saved)
	}

	var found struct {
		Found int
		Notes []struct {
			Path  string
			Lines []string
		}
	}
	search := func(query string) []string {
		t.Helper()
		arguments, _ := json.Marshal(map[string]string{"action": "search", "query": query})
		found.Notes = nil
		if err := json.Unmarshal([]byte(call(string(arguments))), &found); err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, n := range found.Notes {
			paths = append(paths, n.Path)
		}
		return paths
	}
	if got := search("AVENIDA tp1022?"); len(got) != 2 || got[0] != trip || !strings.Contains(strings.Join(found.Notes[0].Lines, "\n"), "TP1022") {
		t.Errorf("the note with both words is not first: %v", got)
	}
	if got := search("xyzzy"); len(got) != 0 {
		t.Error(got)
	}
	if got := search("[(*"); len(got) != 0 {
		t.Error(got)
	}
	// The generated files and the guide are no notes.
	if got := search("Earlier"); len(got) != 0 {
		t.Error(got)
	}
	if err := os.WriteFile(filepath.Join(tool.Folder.Root(), "people/bad.md"), []byte("---\n: [\n---\nZbigniew repairs boilers \xff"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := search("zbigniew"); len(got) != 1 || got[0] != "people/bad.md" {
		t.Errorf("a broken note is not found: %v", got)
	}

	if out := call(`{"action":"read","path":"` + trip + `"}`); !strings.Contains(out, "Hotel Avenida") || !strings.Contains(out, `"revision":`) {
		t.Error(out)
	}
	call(`{"action":"move","path":"` + trip + `","to":"topics/travel/lisbon"}`)
	if got := search("TP1022"); len(got) != 1 || got[0] != "topics/travel/lisbon.md" {
		t.Error(got)
	}
	before := *changes
	if out := call(`{"action":"forget","phrases":["Avenida"]}`); strings.Contains(out, "Avenida") || !strings.Contains(out, "topics/travel/lisbon.md") {
		t.Error(out)
	}
	if got := search("Avenida"); len(got) != 0 {
		t.Error(got)
	}
	call(`{"action":"forget","phrases":["Avenida"]}`)
	if *changes != before+1 {
		t.Errorf("%d changes were reported for one", *changes-before)
	}
}

func TestMemoryToolTellsOfTheCalendarOnce(t *testing.T) {
	tool, _, _ := memoryTool(t)
	starts := time.Date(2027, 3, 13, 1, 0, 0, 0, time.UTC)
	tool.Source = func(context.Context) memory.Source {
		return memory.Source{By: "kami/m", Zone: time.FixedZone("Tokyo", 9*3600), Calendar: func(context.Context, time.Time, time.Time) ([]memory.Event, error) {
			return []memory.Event{{Item: "work/e1", Title: "Dentist", Starts: starts, Ends: starts.Add(time.Hour)}}, nil
		}}
	}
	save := func(arguments string) (out struct {
		Path    string
		Clashes []memory.Clash
	}) {
		t.Helper()
		raw, err := tool.Execute(t.Context(), json.RawMessage(arguments))
		if err == nil {
			err = json.Unmarshal([]byte(raw), &out)
		}
		if err != nil {
			t.Fatal(raw, err)
		}
		return out
	}
	first := save(`{"action":"save","type":"Commitment","title":"Client","body":"x","starts":"2027-03-13T10:30","kind":"meeting"}`)
	if len(first.Clashes) != 1 || first.Clashes[0].B != "calendar:work/e1" || !strings.Contains(first.Clashes[0].Reason, "Dentist (2027-03-13T10:00 to 2027-03-13T11:00)") {
		t.Errorf("%+v", first)
	}
	if again := save(`{"action":"save","path":"` + first.Path + `","add":"Room 4."}`); again.Clashes == nil || len(again.Clashes) != 0 {
		t.Errorf("%+v", again)
	}
}

func TestMemoryToolRefusesWhatItCannotDo(t *testing.T) {
	tool, _, changes := memoryTool(t)
	for _, arguments := range []string{
		`{}`, `{"action":"save"}`, `{"action":"save","title":"x"}`, `{"action":"forget"}`, `{"action":"forget","phrases":[" "]}`,
		`{"action":"search"}`, `{"action":"move","path":"people/a.md"}`, `{"action":"save","body":"x","sources":"mine"}`, `{"target":"user","operations":[]}`,
	} {
		if err := tool.Validate(json.RawMessage(arguments)); err == nil {
			t.Errorf("%s was accepted", arguments)
		}
	}
	for _, arguments := range []string{
		`{"action":"read","path":"../../secret.md"}`, `{"action":"read","path":"people/nobody.md"}`, `{"action":"forget","path":"people/nobody.md"}`,
		`{"action":"save","body":"x","title":"y"}`, `{"action":"save","path":"index.md","body":"x"}`,
	} {
		if out, err := tool.Execute(t.Context(), json.RawMessage(arguments)); err == nil {
			t.Errorf("%s gave %s", arguments, out)
		}
	}
	if *changes != 0 {
		t.Error("a refused call counts as a change")
	}
}

func TestMemoryToolAsksBeforeItForgets(t *testing.T) {
	tool, call, changes := memoryTool(t)
	call(`{"action":"save","place":"people","title":"Anna","body":"Lives in Porto."}`)
	before := *changes
	var asked []string
	tool.Forget = func(_ context.Context, path string, phrases []string) (any, error) {
		asked = append([]string{path}, phrases...)
		return map[string]string{"result": "Waiting for the owner"}, nil
	}
	out, err := tool.Execute(t.Context(), json.RawMessage(`{"action":"forget","path":"people/anna.md","phrases":["Porto"]}`))
	if err != nil || !strings.Contains(out, "Waiting for the owner") || strings.Join(asked, "|") != "people/anna.md|Porto" {
		t.Fatal(out, asked, err)
	}
	if note, err := tool.Folder.Read("people/anna.md"); err != nil || note.Text() != "Lives in Porto." || *changes != before {
		t.Error("the note was changed without the owner", note, err)
	}
}

func TestMemoryToolMergesNotesAndMovesAPart(t *testing.T) {
	tool, call, changes := memoryTool(t)
	call(`{"action":"save","place":"people","title":"Anna","body":"Born on 3 May."}`)
	call(`{"action":"save","place":"people","title":"Anna Silva","body":"Likes tea.\n\nPlays chess."}`)
	call(`{"action":"move","path":"people/anna-silva.md","to":"topics/chess/players.md","text":"Plays chess."}`)
	call(`{"action":"merge","path":"people/anna-silva.md","to":"people/anna.md"}`)
	if *changes != 4 {
		t.Errorf("%d changes were told", *changes)
	}
	if out := call(`{"action":"read","path":"people/anna.md"}`); !strings.Contains(out, "Likes tea.") || !strings.Contains(out, "Born on 3 May.") || strings.Contains(out, "chess") {
		t.Error(out)
	}
	if out := call(`{"action":"read","path":"topics/chess/players.md"}`); !strings.Contains(out, "Plays chess.") {
		t.Error(out)
	}
	if err := tool.Validate(json.RawMessage(`{"action":"merge","path":"people/anna.md"}`)); err == nil {
		t.Error("a merge needs the other note")
	}
}
