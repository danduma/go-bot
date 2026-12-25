package board

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"math/rand/v2"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kami/harness/memory"
)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "storages", "board.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return store, path
}

func run(t *testing.T, s *Store, name, arguments string) (string, error) {
	t.Helper()
	for _, item := range s.Tools() {
		if item.Spec().Name == name {
			if err := item.Validate(json.RawMessage(arguments)); err != nil {
				return "", err
			}
			return item.Execute(context.Background(), json.RawMessage(arguments))
		}
	}
	t.Fatalf("no tool %s", name)
	return "", nil
}

func TestToolsWriteThePagesAndTheySurviveRestart(t *testing.T) {
	store, path := open(t)
	created, err := run(t, store, "goals", `{"operation":"create","title":"Kuala Lumpur stay","category":"other","due":"2026-12-29"}`)
	if err != nil {
		t.Fatal(err)
	}
	var goal Goal
	_ = json.Unmarshal([]byte(created), &goal)
	if _, err := run(t, store, "goals", `{"operation":"create","title":"kuala lumpur stay"}`); err == nil || !strings.Contains(err.Error(), goal.ID) {
		t.Fatalf("duplicate goal: %v", err)
	}
	if _, err := run(t, store, "goals", `{"operation":"update","id":"`+goal.ID+`","progress":"Booked","done":true}`); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, store, "ideas", `{"operation":"replace","ideas":[{"title":"A","detail":"b","category":"Travel","prompt":"Do A"}]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, store, "feed", `{"operation":"post","title":"News","body":"Text","sources":[{"title":"x","url":"https://example.com"}]}`); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"goals", `{"operation":"update","title":"x"}`}, {"goals", `{"operation":"create","title":"x","due":"tomorrow"}`}, {"ideas", `{"operation":"remove"}`}, {"feed", `{"operation":"post","title":"x","body":"y","sources":[{"title":"x","url":"javascript:alert(1)"}]}`}} {
		if _, err := run(t, store, bad[0], bad[1]); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	state := again.Snapshot()
	if len(state.Goals) != 1 || !state.Goals[0].Done || state.Goals[0].CompletedAt == 0 || state.Goals[0].Progress != "Booked" || len(state.Ideas) != 1 || len(state.Feed) != 1 || state.CheckIns != "normal" {
		t.Fatalf("restored: %+v", state)
	}
}

func TestHTTP(t *testing.T) {
	store, _ := open(t)
	refreshed := 0
	enabled := false
	handler := Handler{Store: store, Refresh: func() error {
		if !enabled {
			return ErrDisabled
		}
		refreshed++
		return nil
	}}
	call := func(method, path, body string, want int) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, Path+path, strings.NewReader(body)))
		if recorder.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, recorder.Code, recorder.Body)
		}
		return recorder.Body.String()
	}
	if body := call("GET", "", "", 200); !strings.Contains(body, `"goals":[]`) || strings.Contains(body, "null") {
		t.Fatalf("empty pages: %s", body)
	}
	var goal Goal
	_ = json.Unmarshal([]byte(call("POST", "/goals", `{"title":"Run 10k","category":"health"}`, 201)), &goal)
	call("PATCH", "/goals/"+goal.ID, `{"done":true}`, 200)
	call("PATCH", "/goals/missing", `{"done":true}`, 404)
	call("POST", "/goals", `{"title":" "}`, 400)
	call("DELETE", "/goals/"+goal.ID, "", 204)
	post, _ := store.AddPost(Post{Title: "a", Body: "b"})
	call("PATCH", "/feed/"+post.ID, `{"feedback":"down"}`, 204)
	call("PATCH", "/feed/"+post.ID, `{"feedback":"meh"}`, 400)
	call("PATCH", "/settings", `{"personality":"Dry humour","checkIns":"more"}`, 204)
	call("PATCH", "/settings", `{"checkIns":"always"}`, 400)
	call("POST", "/refresh", "", 409)
	enabled = true
	call("POST", "/refresh", "", 204)
	if state := store.Snapshot(); refreshed != 1 || state.Feed[0].Feedback != "down" || state.CheckIns != "more" {
		t.Fatalf("state: %+v", state)
	}
	if text := store.Sections()[1].Text; !strings.Contains(text, "Dry humour") {
		t.Fatalf("personality: %s", text)
	}
}

func TestThePersonaHasTheNameTheUserChose(t *testing.T) {
	store, path := open(t)
	plain, _ := json.Marshal(store.Sections())
	set := func(body string, code int) {
		t.Helper()
		recorder := httptest.NewRecorder()
		Handler{Store: store}.ServeHTTP(recorder, httptest.NewRequest("PATCH", Path+"/settings", strings.NewReader(body)))
		if recorder.Code != code {
			t.Fatalf("%s: %d %s", body, recorder.Code, recorder.Body)
		}
	}
	// Without a name of its own, nothing the model reads changes.
	set(`{"name":" Kami ","look":"bit:star.dot.sort.rose","shifts":false,"introduced":true}`, 204)
	if now, _ := json.Marshal(store.Sections()); string(now) != string(plain) || store.CalledName() != "Kami" {
		t.Fatalf("default name: %s", now)
	}
	set(`{"name":" Lu\n\"na\"\t II "}`, 204)
	set(`{"look":"<svg>"}`, 400)
	if text := store.Sections()[1].Text; !strings.Contains(text, `"Lu \"na\" II"`) || strings.Contains(text, "\n") {
		t.Fatalf("name section: %s", text)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	Handler{Store: reopened}.ServeHTTP(recorder, httptest.NewRequest("GET", Path+"/settings", nil))
	want := `{"name":"Lu \"na\" II","look":"bit:star.dot.sort.rose","shifts":false,"introduced":true,"feedBrief":"","personality":"","checkIns":"normal"}`
	if strings.TrimSpace(recorder.Body.String()) != want || reopened.CalledName() != `Lu "na" II` {
		t.Fatalf("settings: %s", recorder.Body)
	}
	set(`{"name":""}`, 204)
	if store.CalledName() != "Kami" {
		t.Fatal("an empty name returns to Kami")
	}
}

func TestNoticesStartFromNowAndAreNotRepeated(t *testing.T) {
	store, _ := open(t)
	_ = store.AddNotice("s", "old")
	handler := Handler{Store: store}
	get := func(query string) (result struct {
		Notices []Notice
		Latest  int64
	}) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest("GET", Path+"/notices"+query, nil))
		_ = json.Unmarshal(recorder.Body.Bytes(), &result)
		return result
	}
	first := get("")
	if len(first.Notices) != 0 || first.Latest != 1 {
		t.Fatalf("first contact: %+v", first)
	}
	_ = store.AddMessageNotice("s", "answer", "new")
	if next := get("?after=1"); len(next.Notices) != 1 || next.Notices[0].Text != "new" || next.Notices[0].MessageID != "answer" || next.Latest != 2 {
		t.Fatalf("next: %+v", next)
	}
	if again := get("?after=2"); len(again.Notices) != 0 {
		t.Fatalf("repeated: %+v", again)
	}
}

func remember(t *testing.T, folder *memory.Folder, path string, facts ...string) {
	t.Helper()
	for _, fact := range facts {
		if _, _, err := folder.Save(t.Context(), memory.Note{Path: path, Add: fact}, memory.Source{By: "test"}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUserEditsMemory(t *testing.T) {
	store, _ := open(t)
	remembered := memory.NewFolder(t.TempDir())
	remember(t, remembered, memory.PreferencesPath, "Lives in Madrid", "Speaks Spanish")
	remember(t, remembered, memory.CorePath, "A core fact")
	handler := Handler{Store: store, Memory: remembered}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest("PATCH", Path+"/memory", strings.NewReader(`{"user":"Speaks Spanish\n\n\nTravels in Asia","notes":""}`)))
	if user, notes, _, err := remembered.Texts(); recorder.Code != 200 || err != nil || user != "Speaks Spanish\n\n\nTravels in Asia" || notes != "" {
		t.Fatalf("%d %q %q %v", recorder.Code, user, notes, err)
	}
}

func TestPicturesAreServedOnlyFromTheLibrary(t *testing.T) {
	store, _ := open(t)
	if err := store.AddMedia(Media{ID: "sha256:kept", Prompt: "a boat", Width: 1, Height: 1}); err != nil {
		t.Fatal(err)
	}
	handler := Handler{Store: store, Image: func(_ context.Context, id string) ([]byte, error) {
		return []byte("\x89PNG\r\n\x1a\n" + id), nil
	}}
	for id, want := range map[string]int{"sha256%3Akept": 200, "sha256%3Aother": 404} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest("GET", Path+"/media/"+id, nil))
		if recorder.Code != want || want == 200 && recorder.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("%s: %d %s", id, recorder.Code, recorder.Header())
		}
	}
}

func TestMemoryEditsDoNotRemoveWhatWasLearnedMeanwhile(t *testing.T) {
	store, _ := open(t)
	remembered := memory.NewFolder(t.TempDir())
	remember(t, remembered, memory.PreferencesPath, "Likes tea in the morning", "Likes tea")
	handler := Handler{Store: store, Memory: remembered}
	send := func(method, body string) (int, map[string]string) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, Path+"/memory", strings.NewReader(body)))
		var out map[string]string
		_ = json.Unmarshal(recorder.Body.Bytes(), &out)
		return recorder.Code, out
	}
	_, opened := send("GET", "")
	remember(t, remembered, memory.CorePath, "Learned meanwhile")
	if code, out := send("PATCH", `{"user":"Likes tea","notes":"","revision":"`+opened["revision"]+`"}`); code != 409 || out["error"] != "memory_changed" {
		t.Fatalf("stale edit: %d %v", code, out)
	}
	_, current := send("GET", "")
	// "Likes tea" is part of the other entry, and must still be removable.
	code, out := send("PATCH", `{"user":"Likes tea in the morning","revision":"`+current["revision"]+`"}`)
	if code != 200 || out["user"] != "Likes tea in the morning" || out["notes"] != "Learned meanwhile" || out["revision"] == current["revision"] {
		t.Fatalf("edit: %d %v", code, out)
	}
	many := make([]string, 30)
	for i := range many {
		many[i] = "Fact " + strings.Repeat("x", i+1)
	}
	if code, _ := send("PATCH", `{"user":"`+strings.Join(many, `\n\n`)+`"}`); code != 200 {
		t.Fatalf("large edit: %d", code)
	}
	// The two old files held 1,375 and 2,200 characters. Notes have no such limit.
	long := strings.Repeat("n", 9000)
	if code, after := send("PATCH", `{"notes":"`+long+`"}`); code != 200 || after["notes"] != long {
		t.Fatalf("long edit: %d", code)
	}
	if code, _ := send("PATCH", `{"user":"kept?","notes":"both","revision":"`+out["revision"]+`"}`); code != 409 {
		t.Fatalf("stale edit of both: %d", code)
	}
	if _, after := send("GET", ""); after["user"] == "kept?" {
		t.Fatal("half of a refused edit was saved")
	}
}

func TestDamagedAndUnwritableBoards(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "board.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil || len(store.Snapshot().Goals) != 0 {
		t.Fatalf("damaged board stopped the account: %v", err)
	}
	if store.state.NoticeSeq < 1_000_000_000_000 {
		t.Fatalf("notice numbers restarted at %d", store.state.NoticeSeq)
	}
	kept, _ := filepath.Glob(path + ".damaged-*")
	if len(kept) != 1 {
		t.Fatalf("damaged file was not kept: %v", kept)
	}
	blocker := filepath.Join(folder, "file")
	_ = os.WriteFile(blocker, nil, 0o600)
	store, err = Open(filepath.Join(folder, "later", "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	store.path = filepath.Join(blocker, "board.json")
	recorder := httptest.NewRecorder()
	Handler{Store: store}.ServeHTTP(recorder, httptest.NewRequest("POST", Path+"/goals", strings.NewReader(`{"title":"Goal","category":"other"}`)))
	if recorder.Code != 503 || strings.Contains(recorder.Body.String(), folder) {
		t.Fatalf("storage failure: %d %s", recorder.Code, recorder.Body)
	}
}

func TestLibraryThumbnails(t *testing.T) {
	store, _ := open(t)
	if err := store.AddMedia(Media{ID: "sha256:big", Prompt: "p", Width: 960, Height: 480}); err != nil {
		t.Fatal(err)
	}
	picture := image.NewRGBA(image.Rect(0, 0, 960, 480))
	noise := rand.New(rand.NewPCG(1, 2))
	for i := range picture.Pix {
		picture.Pix[i] = byte(noise.Uint32()) | 0x80
	}
	var original bytes.Buffer
	_ = png.Encode(&original, picture)
	handler := NewHandler(Handler{Store: store, Image: func(context.Context, string) ([]byte, error) { return original.Bytes(), nil }})
	get := func(query string) []byte {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest("GET", Path+"/media/sha256%3Abig"+query, nil))
		return recorder.Body.Bytes()
	}
	if !bytes.Equal(get(""), original.Bytes()) {
		t.Fatal("the original changed")
	}
	small := get("?size=thumb")
	size, _, err := image.DecodeConfig(bytes.NewReader(small))
	if err != nil || size.Width != 480 || size.Height != 240 || len(small) >= original.Len() {
		t.Fatalf("thumbnail: %+v %d %v", size, len(small), err)
	}
}

func TestThePromptExplainsTheMarkersThatClientsDraw(t *testing.T) {
	store, _ := open(t)
	text := store.Sections()[0].Text
	for _, want := range []string{"language is replies", "[[react:🎉]]"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing from %q", want, text)
		}
	}
}

func TestAGoalBelongsToATopic(t *testing.T) {
	store, path := open(t)
	if _, err := run(t, store, "goals", `{"operation":"create","title":"Early","topic":"travel"}`); err == nil {
		t.Fatal("a topic was taken without a check")
	}
	archived := false
	store.CheckTopic = func(slug string) error {
		if slug != "travel" || archived {
			return errors.New("no such topic")
		}
		return nil
	}
	if _, err := run(t, store, "goals", `{"operation":"create","title":"See Lisbon","topic":"nowhere"}`); err == nil {
		t.Fatal("an unknown topic was accepted")
	}
	out, err := run(t, store, "goals", `{"operation":"create","title":"See Lisbon","topic":"travel"}`)
	if err != nil || !strings.Contains(out, `"topic":"travel"`) {
		t.Fatal(out, err)
	}
	if _, err := run(t, store, "feed", `{"operation":"post","title":"News","body":"Text","topic":"Trains and boats"}`); err != nil {
		t.Fatal(err) // What a post is about is free text.
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	state := store.Snapshot()
	if len(state.Goals) != 1 || state.Goals[0].Topic != "travel" || state.Feed[0].Topic != "Trains and boats" {
		t.Fatalf("%+v", state)
	}
	archived = true
	store.CheckTopic = func(string) error { return errors.New("archived") }
	handler := NewHandler(Handler{Store: store})
	for _, step := range []struct {
		body, topic string
		code        int
	}{
		{`{"topic":"travel","progress":"Booked"}`, "travel", 200}, // It stays where it is.
		{`{"topic":"work"}`, "travel", 400},
		{`{"progress":"Packed"}`, "travel", 200},
		{`{"topic":""}`, "", 200},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest("PATCH", Path+"/goals/"+state.Goals[0].ID, strings.NewReader(step.body)))
		if goal := store.Snapshot().Goals[0]; recorder.Code != step.code || goal.Topic != step.topic {
			t.Fatalf("%s: %d %s %+v", step.body, recorder.Code, recorder.Body, goal)
		}
	}
}
