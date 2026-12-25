package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kami/harness/memory"
	"kami/harness/schedule"
	"kami/harness/session"
	"kami/internal/hostruntime"
	"kami/internal/topics"
)

// testDuties has the real notes and a real schedule file.
func testDuties(t *testing.T, service *topics.Service, root string, publish func(topics.Topic)) *topics.Duties {
	t.Helper()
	duties, _ := testDutySchedules(t, service, root, publish)
	return duties
}

func testDutySchedules(t *testing.T, service *topics.Service, root string, publish func(topics.Topic)) (*topics.Duties, *schedule.Service) {
	t.Helper()
	schedules, err := schedule.NewHostService(schedule.FileStore{Path: filepath.Join(root, "schedule.json")},
		func(context.Context, string) error { return nil },
		func(context.Context, string, string) (string, error) {
			return "", errors.New("nothing is due in this test")
		})
	if err != nil {
		t.Fatal(err)
	}
	duties, err := topics.NewDuties(service, schedules, filepath.Join(root, "duties.json"), publish)
	if err != nil {
		t.Fatal(err)
	}
	if err := schedules.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(schedules.Close)
	return duties, schedules
}

func TestDutiesAreListedPausedAndRemovedOverHTTP(t *testing.T) {
	root := t.TempDir()
	store := sessionformat.FileStore{Root: filepath.Join(root, "sessions"), ProjectCWD: root, Claim: (&sessionformat.ProcessClaims{}).Acquire}
	service := topics.New(memory.NewFolder(filepath.Join(root, "memory")), filepath.Join(root, "topics.json"), topicTestChats{store})
	topic, err := service.Create(t.Context(), "Marketing")
	if err != nil {
		t.Fatal(err)
	}
	var published []string
	duties, schedules := testDutySchedules(t, service, root, func(topic topics.Topic) { published = append(published, topic.Slug) })
	posts, err := duties.Set(t.Context(), topic.Slug, topics.DutyChange{Title: "Draft posts", When: topics.OnSchedule,
		Schedule: "DTSTART;TZID=Europe/London:20270104T090000\nRRULE:FREQ=WEEKLY;BYDAY=MO", Instructions: "Draft three posts."})
	if err != nil {
		t.Fatal(err)
	}
	// Notes may have names in any language, and clients escape them.
	news, err := duties.Set(t.Context(), topic.Slug, topics.DutyChange{Title: "回复评论", When: topics.OnNews, Instructions: "Draft an answer."})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewNativeHostHTTP(&hostruntime.NativeHost{}, NativeWorkerHTTPOptions{Topics: service, Duties: duties})
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequest(method, path, strings.NewReader(body)))
		if out.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, out.Code, out.Body)
		}
		return out.Body.Bytes()
	}
	list := func(query string) []topics.TopicDuties {
		t.Helper()
		var page struct{ Topics []topics.TopicDuties }
		if err := json.Unmarshal(call("GET", "/v1/topics"+query, "", 200), &page); err != nil {
			t.Fatal(err)
		}
		return page.Topics
	}
	rows := list("")
	if len(rows) != 1 || rows[0].Topic != topic || len(rows[0].Duties) != 2 {
		t.Fatalf("%+v", rows)
	}
	if !slices.ContainsFunc(rows[0].Duties, func(duty topics.Duty) bool {
		return duty.Path == posts.Path && duty.ScheduleID == posts.ScheduleID && duty.NextRun != "" && !duty.Paused
	}) {
		t.Fatalf("%+v", rows[0].Duties)
	}

	base := "/v1/topics/" + topic.Slug + "/duties/"
	for _, paused := range []bool{true, false, true} {
		published = nil
		var duty topics.Duty
		body, status := `{"paused":true}`, "paused"
		if !paused {
			body, status = `{"paused":false}`, "active"
		}
		if err := json.Unmarshal(call("PATCH", base+posts.Slug, body, 200), &duty); err != nil || duty.Path != posts.Path || duty.Paused != paused {
			t.Fatalf("%+v %v", duty, err)
		}
		if entry, err := schedules.ViewTask(posts.ScheduleID); err != nil || entry.Status != status {
			t.Fatalf("%+v %v", entry, err)
		}
		if !slices.Contains(published, topic.Slug) {
			t.Fatal("the clients were not told")
		}
	}
	note := filepath.Join(root, "memory", filepath.FromSlash(news.Path))
	name := url.PathEscape(news.Slug)
	call("PATCH", base+name, `{"paused":true}`, 200)
	if data, err := os.ReadFile(note); err != nil || !strings.Contains(string(data), "paused") {
		t.Fatalf("%s %v", data, err)
	}
	call("DELETE", base+name, "", 204)
	if _, err := os.Stat(note); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the note is still there", err)
	}
	call("DELETE", base+posts.Slug, "", 204)
	if _, err := schedules.ViewTask(posts.ScheduleID); !errors.Is(err, schedule.ErrNotFound) {
		t.Fatal("the schedule outlived its duty", err)
	}
	if rows := list(""); len(rows) != 1 || rows[0].Duties == nil || len(rows[0].Duties) != 0 {
		t.Fatalf("%+v", rows)
	}

	call("DELETE", base+posts.Slug, "", 404)
	call("PATCH", base+"missing", `{"paused":true}`, 404)
	call("PATCH", "/v1/topics/missing/duties/"+posts.Slug, `{"paused":true}`, 404)
	call("PATCH", base+posts.Slug, `{}`, 400)
	call("GET", base+posts.Slug, "", 405)
	call("PATCH", base+posts.Slug+"/more", `{"paused":true}`, 404)
	call("DELETE", "/v1/topics/"+topic.Slug, "", 204)
	if len(list("")) != 0 || len(list("?archived=true")) != 1 {
		t.Fatal("archived topics are listed only when asked for")
	}
}
