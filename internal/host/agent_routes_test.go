package host

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"kami/internal/cliagents"
	"kami/internal/cliagents/tasks"
	"kami/internal/httpapi"
	"kami/internal/sessionmeta"
	"kami/internal/testsupport/clifixture"
)

func one(t *testing.T, value map[string]any, list string) map[string]any {
	t.Helper()
	all, ok := value[list].([]any)
	if !ok || len(all) != 1 {
		t.Fatalf("%s: %v", list, value)
	}
	return all[0].(map[string]any)
}

func (b *agentBench) saved(id string) cliagents.Account {
	b.Helper()
	state, err := b.host.Manager.Accounts.Installs.Store.Read()
	b.must(err)
	at := slices.IndexFunc(state.Accounts, func(a cliagents.Account) bool { return a.ID == id })
	if at < 0 {
		b.Fatal("no account", id)
	}
	return state.Accounts[at]
}

func TestTheOwnerManagesAccounts(t *testing.T) {
	tape, _ := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	b.publish("1.0.0")
	empty := b.ask("GET", "", "", 200)
	if accounts, ok := empty["accounts"].([]any); !ok || len(accounts) != 0 || len(empty["clis"].([]any)) != len(cliagents.Specs()) || empty["bootId"] == "" {
		t.Fatal(empty)
	}
	b.ask("POST", "/accounts", `{"cli":"nothing"}`, 400)
	b.ask("POST", "/accounts", `{"cli":"codex","surprise":1}`, 400)
	b.ask("POST", "/accounts", `{"cli":"agy","forChannels":true}`, 400)
	attempt := b.ask("POST", "/accounts", `{"cli":"codex","name":"Work","note":"for big changes"}`, 201)
	first, id := attempt["accountId"].(string), attempt["id"].(string)
	b.finishSignIn(cliagents.SignInAttempt{ID: id, AccountID: first}, "anna")
	b.ask("POST", "/sign-ins/"+id+"/code", `{"code":""}`, 400)
	b.ask("POST", "/sign-ins/"+id+"/code", `{"code":"1234"}`, 409)
	b.ask("POST", "/sign-ins/none/code", `{"code":"1234"}`, 404)

	snapshot := b.ask("GET", "", "", 200)
	account := one(t, snapshot, "accounts")
	if account["signedIn"] != true || snapshot["bootId"] != empty["bootId"] || snapshot["revision"].(float64) <= empty["revision"].(float64) {
		t.Fatal(snapshot)
	}
	if _, isList := account["models"].([]any); !isList || account["account"].(map[string]any)["note"] != "for big changes" {
		t.Fatal(account)
	}
	refreshed := b.ask("POST", "/accounts/"+first+"/refresh", "", 200)
	if windows := refreshed["quota"].(map[string]any)["windows"].([]any); windows[0].(map[string]any)["usedPercent"] != 10.0 {
		t.Fatal(refreshed)
	}
	b.ask("POST", "/accounts/none/refresh", "", 404)

	edited := b.ask("PATCH", "/accounts/"+first, `{"name":"Office","enabled":false}`, 200)["account"].(map[string]any)
	if edited["name"] != "Office" || edited["enabled"] != false || edited["note"] != "for big changes" {
		t.Fatal(edited)
	}
	b.ask("PATCH", "/accounts/"+first, `{"name":" "}`, 400)
	b.ask("PATCH", "/accounts/none", `{"note":"x"}`, 404)

	again := b.ask("POST", "/accounts/"+first+"/sign-in", `{}`, 201)
	retried := b.ask("POST", "/accounts/"+first+"/sign-in", `{}`, 201)
	if again["askedAt"] == attempt["askedAt"] || retried["askedAt"] != again["askedAt"] {
		t.Fatalf("asked at %v, then %v, and tried again at %v", attempt["askedAt"], again["askedAt"], retried["askedAt"])
	}
	again = retried
	if again["accountId"] != first {
		t.Fatal(again)
	}
	b.ask("DELETE", "/sign-ins/"+again["id"].(string), "", 204)
	b.ask("DELETE", "/sign-ins/none", "", 404)
	b.ask("POST", "/accounts/none/sign-in", `{}`, 404)

	second := b.signIn("Home", "ben")
	b.ask("PUT", "/order", `{"accounts":["`+second+`","`+first+`"]}`, 204)
	b.ask("PUT", "/order", `{"accounts":["`+second+`","`+second+`"]}`, 400)
	b.ask("PUT", "/order", `{"accounts":["none"]}`, 404)
	if all := b.ask("GET", "", "", 200)["accounts"].([]any); all[0].(map[string]any)["account"].(map[string]any)["id"] != second {
		t.Fatal(all)
	}
	b.ask("DELETE", "/accounts/"+first, "", 204)
	b.ask("DELETE", "/accounts/"+first, "", 404)
	b.mu.Lock()
	defer b.mu.Unlock()
	if !slices.ContainsFunc(b.told, func(name string) bool { return strings.HasPrefix(name, "agent.account.") }) {
		t.Fatalf("the event stream heard only %q", b.told)
	}
}

func TestTheOwnerChangesVersions(t *testing.T) {
	tape, _ := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	b.ask("POST", "/clis/codex/previous-version", "", 409)
	b.publish("1.0.0")
	if got := b.ask("POST", "/clis/codex/install", "", 200); got["version"] != "1.0.0" || got["installing"] != false {
		t.Fatal(got)
	}
	b.publish("1.1.0")
	if got := b.ask("POST", "/clis/codex/update", "", 200); got["version"] != "1.1.0" || got["previous"] != "1.0.0" {
		t.Fatal(got)
	}
	if got := b.ask("POST", "/clis/codex/previous-version", "", 200); got["version"] != "1.0.0" {
		t.Fatal(got)
	}
	b.ask("POST", "/clis/codex/previous-version", "", 409)
	b.ask("POST", "/clis/nothing/install", "", 404)
	b.registry.Fail(clifixture.Down)
	if got := b.ask("POST", "/clis/claude/install", "", 502); got["message"] == "" {
		t.Fatal(got)
	}
}

func TestTheOwnerDirectsTasks(t *testing.T) {
	tape, finish := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	b.shells.open(b.chat, func() taskDesk {
		desk := b.desk(b.chat)
		desk.approval = func(context.Context) tasks.Approval {
			return tasks.Approval{Duties: []string{"duties/a.md"}, AskFirst: true}
		}
		return desk
	}(), nil)
	started := b.ask("POST", "/tasks", `{"description":"Fix it","prompt":"Fix the bug."}`, 201)
	task := started["task"].(map[string]any)
	id := task["id"].(string)
	if task["parent"] != b.chat || task["job"] == "" || task["askFirst"] != nil {
		t.Fatal(task)
	}
	b.ask("POST", "/tasks", `{"description":"Fix it"}`, 400)
	b.ask("POST", "/tasks", `{"description":"Fix it","prompt":"x","sessionId":"`+uuid.NewString()+`"}`, 404)
	b.ask("POST", "/tasks", `{"description":"Fix it","prompt":"x","sessionId":"nonsense"}`, 404)
	channel := uuid.NewString()
	b.must((&sessionmeta.Store{Root: sessionmeta.Directory(b.root)}).Write(sessionmeta.Record{SessionID: channel, OwnerScope: "channel"}))
	// Refused for whose chat it is, although it is open and could give work.
	_, err := b.native.Activate(t.Context(), channel, false)
	b.must(err)
	b.shells.open(channel, b.desk(channel), nil)
	b.ask("POST", "/tasks", `{"description":"Fix it","prompt":"x","sessionId":"`+channel+`"}`, 404)

	list := b.ask("GET", "/tasks?active=true&sessionId="+b.chat, "", 200)
	if one(t, list, "tasks")["task"].(map[string]any)["id"] != id || list["revision"].(float64) < 1 {
		t.Fatal(list)
	}
	if none := b.ask("GET", "/tasks?sessionId="+uuid.NewString(), "", 200)["tasks"].([]any); len(none) != 0 {
		t.Fatal(none)
	}
	b.ask("POST", "/tasks/"+id+"/messages", `{"text":""}`, 400)
	b.ask("POST", "/tasks/none/messages", `{"text":"Hello"}`, 404)
	b.ask("GET", "/tasks/none", "", 404)
	b.ask("POST", "/tasks/none/stop", "", 404)
	finish()
	eventually(t, "the task is done", func() bool { return b.ask("GET", "/tasks/"+id, "", 200)["state"] == "completed" })
	b.mu.Lock()
	if queued, began := slices.Index(b.told, "agent.task.queued"), slices.Index(b.told, "agent.task.started"); queued < 0 || began < queued {
		t.Errorf("the event stream heard only %q", b.told)
	}
	b.mu.Unlock()
	if detail := b.ask("GET", "/tasks/"+id, "", 200); detail["result"] == nil || detail["bootId"] != list["bootId"] || detail["revision"].(float64) <= list["revision"].(float64) {
		t.Fatal(detail)
	}
	if left := b.ask("GET", "/tasks?active=true", "", 200)["tasks"].([]any); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestTheOwnerNamesTasksInAnyScript(t *testing.T) {
	b := newAgentBench(t, codexTurns(t, "Done."))
	for label, status := range map[string]int{strings.Repeat("列", 41): 201, strings.Repeat("ж", 61): 201, strings.Repeat("列", 120): 201, strings.Repeat("列", 121): 400} {
		answer := b.ask("POST", "/tasks", `{"description":"`+label+`","job":"`+label+`","prompt":"Go."}`, status)
		if status != 201 {
			continue
		}
		if task := answer["task"].(map[string]any); task["description"] != label || task["job"] != label {
			t.Fatal(task)
		}
	}
}

func TestStoppingATaskOfTheOwner(t *testing.T) {
	tape, _ := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	id := b.ask("POST", "/tasks", `{"description":"Fix it","prompt":"Fix the bug."}`, 201)["task"].(map[string]any)["id"].(string)
	b.ofTask(id)
	b.ask("POST", "/tasks/"+id+"/messages", `{"text":"And the other one."}`, 202)
	b.ask("POST", "/tasks/"+id+"/stop", "", 204)
	eventually(t, "the task is stopped", func() bool { return b.ask("GET", "/tasks/"+id, "", 200)["state"] == "cancelled" })
}

func TestRemovingAnAccountStopsItsTasksOnlyWhenTold(t *testing.T) {
	tape, _ := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	b.publish("1.0.0")
	id := b.signIn("Work", "anna")
	account := b.saved(id)
	b.account.Store(&account)
	started, err := b.host.Tasks.Start(t.Context(), tasks.Start{Asker: b.chat, Workspace: t.TempDir(), Job: "Operations", Description: "Tidy", Prompt: "Work."})
	b.must(err)
	eventually(t, "the task works on the account", func() bool {
		status := one(t, b.ask("GET", "/tasks", "", 200), "tasks")
		return status["state"] == "running"
	})
	helper, err := b.host.Tasks.StartHelper(t.Context(), started.Task.ID, tasks.HelperStart{Name: "Cleaner", Job: "Operations", Prompt: "Clean."})
	b.must(err)
	using := b.ask("DELETE", "/accounts/"+id, "", 409)
	if list := using["tasks"].([]any); using["error"] != "account_in_use" || len(list) != 2 {
		t.Fatal(using)
	}
	if state := one(t, b.ask("GET", "/tasks", "", 200), "tasks")["state"]; state != "running" {
		t.Fatal(state)
	}
	b.ask("DELETE", "/accounts/"+id+"?stopActivity=true", "", 204)
	for _, task := range []string{started.Task.ID, helper.Task.ID} {
		eventually(t, "the work is stopped", func() bool { return b.ask("GET", "/tasks/"+task, "", 200)["state"] == "cancelled" })
	}
	if left := b.ask("GET", "", "", 200)["accounts"].([]any); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestEveryDocumentedAgentRouteExists(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	tape, _ := heldTurn(t, "start", "Done.")
	b, count := newAgentBench(t, tape), 0
	b.registry.Fail(clifixture.Down)
	for path, operations := range document.Paths {
		if path != httpapi.AgentsPath && !strings.HasPrefix(path, httpapi.AgentsPath+"/") {
			continue
		}
		for method := range operations {
			if method == "parameters" {
				continue
			}
			count++
			out := httptest.NewRecorder()
			b.routes.ServeHTTP(out, httptest.NewRequest(strings.ToUpper(method), strings.NewReplacer("{id}", "missing", "{cli}", "missing").Replace(path), strings.NewReader(`{}`)))
			// An unknown route answers in plain text.
			if out.Header().Get("Content-Type") != "application/json" {
				t.Errorf("%s %s is documented but not served", method, path)
			}
		}
	}
	if count != 17 {
		t.Errorf("the reference documents %d operations; the handler serves 17", count)
	}
}

func TestAgentRoutesSayWhenThereAreNoAgents(t *testing.T) {
	out := httptest.NewRecorder()
	agentRoutes(t.TempDir(), nil, &chatShells{}, nil, nil).ServeHTTP(out, httptest.NewRequest("GET", "/v1/agents", nil))
	if out.Code != http.StatusServiceUnavailable || !strings.Contains(out.Body.String(), "agents_unavailable") {
		t.Fatal(out.Code, out.Body)
	}
}
