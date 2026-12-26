package cliagents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// accountCodex speaks as codex 0.180.0 does about accounts. The test is the person: what it
// writes to the file page is who signs in there. The program says in the file overlap if two
// sign-ins ran at once.
const accountCodex = `cd "$CODEX_HOME"; while read -r line; do
id=$(printf %s "$line" | sed 's/.*"id":\([0-9]*\).*/\1/')
say() { echo "{\"id\":$id,\"result\":$1}"; }
no() { echo "{\"id\":$id,\"error\":{\"code\":-32600,\"message\":\"codex account authentication required\"}}"; }
who=$(cat auth.json 2>/dev/null)
case "$line" in
*'"initialize"'*) say '{"userAgent":"stand-in"}';;
*account/login/start*)
  mkdir signing 2>/dev/null || touch overlap
  trap 'sleep 0.2; rmdir signing; exit 1' TERM
  say '{"type":"chatgptDeviceCode","loginId":"L","verificationUrl":"https://auth.openai.com/codex/device","userCode":"ABCD-EFGH"}'
  until [ -f page ]; do sleep 0.02; done
  mv page auth.json; rmdir signing; trap - TERM
  echo '{"method":"account/login/completed","params":{"loginId":"L","success":true,"error":null}}';;
*account/read*) if [ -n "$who" ]; then say "{\"account\":{\"type\":\"chatgpt\",\"email\":\"$who\",\"planType\":\"plus\"},\"userId\":\"user $who\"}"; else say '{"account":null}'; fi;;
*account/logout*) rm auth.json; say '{}';;
*account/rateLimits/read*) echo x >> asked; sleep 0.1; if [ -z "$who" ]; then no; else say "{\"rateLimits\":{\"limitId\":\"codex\",\"planType\":\"plus\",\"primary\":{\"usedPercent\":$(cat used 2>/dev/null || echo 10),\"windowDurationMins\":300,\"resetsAt\":$(cat resets 2>/dev/null || echo 4102444800)}}}"; fi;;
*model/list*) if [ -z "$who" ]; then no; else say '{"data":[{"id":"first","displayName":"First"}]}'; fi;;
*thread/start*) echo T > thread; say '{"thread":{"id":"T"}}';;
*thread/resume*) if [ -f thread ]; then say '{"thread":{"id":"T"}}'; else echo "{\"id\":$id,\"error\":{\"code\":-32600,\"message\":\"no rollout found\"}}"; fi;;
*turn/start*)
  message=$(printf %s "$line" | sed 's/.*"clientUserMessageId":"\([^"]*\)".*/\1/'); turn=turn-$id
  say "{\"turn\":{\"id\":\"$turn\",\"status\":\"inProgress\"}}"
  echo "{\"method\":\"turn/started\",\"params\":{\"threadId\":\"T\",\"turn\":{\"id\":\"$turn\",\"status\":\"inProgress\"}}}"
  echo "{\"method\":\"item/completed\",\"params\":{\"threadId\":\"T\",\"turnId\":\"$turn\",\"item\":{\"type\":\"userMessage\",\"id\":\"u\",\"clientId\":\"$message\",\"content\":[]}}}"
  echo "{\"method\":\"item/completed\",\"params\":{\"threadId\":\"T\",\"turnId\":\"$turn\",\"item\":{\"type\":\"agentMessage\",\"id\":\"a\",\"text\":\"I am $who\"}}}"
  echo "{\"method\":\"turn/completed\",\"params\":{\"threadId\":\"T\",\"turn\":{\"id\":\"$turn\",\"status\":\"completed\"}}}";;
esac; done`

// people is a Host's accounts with Codex and somebody to sign in.
type people struct {
	*computer
	installs *Installs
	accounts *Accounts

	mu   sync.Mutex
	told []string
	data map[string]any // the last of each name
}

// slowly looks at nothing by itself, so a test sees only what it asks for.
var slowly = accountTiming{look: time.Hour, retry: time.Hour, models: time.Hour, quota: time.Minute, signIn: time.Minute, keep: time.Hour}

func newPeople(t *testing.T, timing accountTiming) *people {
	c := newComputer(t)
	c.codex("1.0.0", accountCodex)
	p := &people{computer: c, installs: c.open(), data: map[string]any{}}
	environments := Environments{Folders: c.folders, Programs: c.programs(), Home: func(bool) []string { return []string{"PATH=/usr/bin:/bin"} }}
	p.accounts = openAccounts(context.Background(), AccountsOptions{Installs: p.installs, Environments: environments, Models: NewModelLists(p.installs, environments),
		Tell: func(name string, data any) {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.told, p.data[name] = append(p.told, strings.TrimPrefix(name, "agent.")), data
		}}, timing)
	t.Cleanup(p.accounts.Close)
	return p
}

func (p *people) events(about string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(p.told), func(name string) bool { return !strings.HasPrefix(name, about) })
}

func (p *people) begin(r SignInRequest) SignInAttempt {
	p.t.Helper()
	attempt, err := p.accounts.SignIn(r)
	must(p.t, err)
	return attempt
}

// eventually waits for something that another goroutine or a program does.
func eventually(t *testing.T, what string, reached func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !reached(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s did not happen", what)
		}
	}
}

func (p *people) reaches(id string, states ...SignInState) SignInAttempt {
	p.t.Helper()
	var now SignInAttempt
	eventually(p.t, "the state "+string(states[0]), func() bool {
		var err error
		now, err = p.accounts.Attempt(id)
		must(p.t, err)
		if now.ended() && !slices.Contains(states, now.State) {
			p.t.Fatalf("the sign-in ended as %+v", now)
		}
		return slices.Contains(states, now.State)
	})
	return now
}

func (p *people) file(account, name string) string {
	return filepath.Join(p.folders.Account(Account{ID: account, CLI: Codex}), name)
}

func (p *people) write(account, name, content string) {
	p.t.Helper()
	// Whole at once, because the program waits for it.
	must(p.t, os.WriteFile(p.file(account, name)+".part", []byte(content), 0o600))
	must(p.t, os.Rename(p.file(account, name)+".part", p.file(account, name)))
}

func (p *people) login(account string) string {
	data, _ := os.ReadFile(p.file(account, "auth.json"))
	return string(data)
}

// signedIn adds an account, or signs one in again.
func (p *people) signedIn(account, who string) string {
	p.t.Helper()
	attempt := p.begin(SignInRequest{Account: account, CLI: Codex})
	p.reaches(attempt.ID, WaitingForYou)
	p.write(attempt.AccountID, "page", who)
	p.reaches(attempt.ID, SignInDone)
	return attempt.AccountID
}

func (p *people) saved() []Account {
	p.t.Helper()
	state, err := p.installs.Store.Read()
	must(p.t, err)
	return state.Accounts
}

func (p *people) status(id string) AccountStatus {
	p.t.Helper()
	all, err := p.accounts.Status()
	must(p.t, err)
	for _, status := range all {
		if status.Account.ID == id {
			return status
		}
	}
	p.t.Fatalf("no account %s in %+v", id, all)
	return AccountStatus{}
}

func TestAnAccountIsAddedAndSignedIn(t *testing.T) {
	p := newPeople(t, slowly)
	attempt := p.begin(SignInRequest{CLI: Codex, Note: "for code"})
	same(t, "state at first", attempt.State, Installing) // Codex is not there yet.
	waiting := p.reaches(attempt.ID, WaitingForYou)
	same(t, "link and code", []string{waiting.URL, waiting.UserCode}, []string{"https://auth.openai.com/codex/device", "ABCD-EFGH"})
	if err := p.accounts.GiveCode(attempt.ID, "x"); !errors.Is(err, ErrNoCodeNow) {
		t.Errorf("a code for a page that gives none: %v", err)
	}
	same(t, "signed in while waiting", p.status(attempt.AccountID).SignedIn, false)
	p.write(attempt.AccountID, "page", "a@example.com")
	p.reaches(attempt.ID, SignInDone)

	id := attempt.AccountID
	eventually(t, "the quota and the models", func() bool { s := p.status(id); return s.Quota.Known && len(s.Models) == 1 })
	status := p.status(id)
	same(t, "signed in", status.SignedIn, true)
	same(t, "name, note", []string{status.Account.Name, status.Account.Note}, []string{"Codex", "for code"})
	same(t, "who and plan", []string{status.Account.Login.Name, status.Account.Login.Plan}, []string{"a@example.com", "plus"})
	same(t, "used", status.Quota.Windows[0].UsedPercent, 10)
	same(t, "the last sign-in", status.SignIn.State, SignInDone)
	same(t, "events", p.events("signin"), []string{"signin.started", "signin.link", "signin.completed"})
	same(t, "news of the models", p.events("models"), []string{"models.changed"})
	if entries, err := os.ReadDir(p.folders.Session("")); err != nil || len(entries) > 0 {
		t.Errorf("sessions are left: %v %v", entries, err)
	}

	second := p.signedIn("", "b@example.com")
	accounts := p.saved()
	same(t, "both", []string{accounts[0].ID, accounts[1].ID}, []string{id, second})
	same(t, "the second one's name", accounts[1].Name, "Codex 2")
	if one, other := accounts[0].Login.Keys[""], accounts[1].Login.Keys[""]; one == "" || one == other {
		t.Errorf("two people have the keys %q and %q", one, other)
	}
}

func TestASignInThatIsCancelled(t *testing.T) {
	p := newPeople(t, slowly)
	attempt := p.begin(SignInRequest{CLI: Codex})
	p.reaches(attempt.ID, WaitingForYou)
	must(t, p.accounts.CancelSignIn(attempt.ID))
	same(t, "reason", p.reaches(attempt.ID, SignInFailed).Reason, SignInCancelled)
	same(t, "accounts", len(p.saved()), 0)
	if _, err := os.Stat(p.file(attempt.AccountID, "")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("its folder is left: %v", err)
	}
	same(t, "events", p.events(""), []string{"signin.started", "signin.link", "account.removed", "signin.failed"})

	id := p.signedIn("", "a@example.com")
	attempt = p.begin(SignInRequest{Account: id})
	p.reaches(attempt.ID, WaitingForYou)
	must(t, p.accounts.CancelSignIn(attempt.ID))
	p.reaches(attempt.ID, SignInFailed)
	same(t, "login after cancelling the second sign-in", p.login(id), "a@example.com")
	same(t, "signed in after it", p.status(id).SignedIn, true)
}

// A chat shows a sign-in at the message that asked for it, also when it needed another try.
func TestASignInSaysWhenItWasAskedFor(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.signedIn("", "a@example.com")
	before := time.Now()
	asked := p.begin(SignInRequest{Account: id})
	if asked.AskedAt.Before(before) || asked.AskedAt.After(time.Now()) {
		t.Fatalf("asked at %v, after %v", asked.AskedAt, before)
	}
	p.reaches(asked.ID, WaitingForYou)
	same(t, "in the status", p.status(id).SignIn.AskedAt, asked.AskedAt)
	again := p.begin(SignInRequest{Account: id, Again: true})
	same(t, "another try", again.AskedAt, asked.AskedAt)
	p.reaches(again.ID, WaitingForYou)
	p.write(id, "page", "a@example.com")
	p.reaches(again.ID, SignInDone)
	if later := p.begin(SignInRequest{Account: id, Again: true}); !later.AskedAt.After(asked.AskedAt) {
		t.Errorf("a new sign-in after one that worked has the old time %v", later.AskedAt)
	}
}

func TestTryingAgainRightAfterCancelling(t *testing.T) {
	p := newPeople(t, slowly)
	first := p.begin(SignInRequest{CLI: Codex})
	p.reaches(first.ID, WaitingForYou)
	must(t, p.accounts.CancelSignIn(first.ID))
	second := p.begin(SignInRequest{Account: first.AccountID}) // The first one's CLI has not ended yet.
	p.reaches(second.ID, WaitingForYou)
	same(t, "reason of the first", p.reaches(first.ID, SignInFailed).Reason, SignInCancelled)
	p.write(first.AccountID, "page", "a@example.com")
	p.reaches(second.ID, SignInDone)
	same(t, "accounts", len(p.saved()), 1)
	same(t, "signed in", p.status(first.AccountID).SignedIn, true)
}

func TestCancellingTheSecondTryToo(t *testing.T) {
	p := newPeople(t, slowly)
	first := p.begin(SignInRequest{CLI: Codex})
	p.reaches(first.ID, WaitingForYou)
	must(t, p.accounts.CancelSignIn(first.ID))
	second := p.begin(SignInRequest{Account: first.AccountID})
	must(t, p.accounts.CancelSignIn(second.ID))
	p.reaches(second.ID, SignInFailed)
	same(t, "accounts", len(p.saved()), 0)
	// The folder goes only when the first one's CLI has ended.
	same(t, "events", p.events(""), []string{"signin.started", "signin.link", "signin.started", "signin.failed", "account.removed", "signin.failed"})
	if _, err := p.accounts.SignIn(SignInRequest{Account: first.AccountID}); !errors.Is(err, ErrNoAccount) {
		t.Errorf("a sign-in for an account that has gone: %v", err)
	}
}

func TestASignInThatNobodyFinishes(t *testing.T) {
	timing := slowly
	timing.signIn = 500 * time.Millisecond
	p := newPeople(t, timing)
	attempt := p.begin(SignInRequest{CLI: Codex})
	p.reaches(attempt.ID, SignInExpired)
	same(t, "events", p.events("signin"), []string{"signin.started", "signin.link", "signin.expired"})
	same(t, "accounts, for another try", len(p.saved()), 1)
}

func TestTheSameLoginTwice(t *testing.T) {
	p := newPeople(t, slowly)
	first := p.signedIn("", "a@example.com")
	repeat := func(account string) SignInAttempt {
		attempt := p.begin(SignInRequest{Account: account, CLI: Codex})
		p.reaches(attempt.ID, WaitingForYou)
		p.write(attempt.AccountID, "page", "a@example.com")
		ended := p.reaches(attempt.ID, SignInFailed)
		same(t, "reason and the account that has it", []string{ended.Reason, ended.SameAs}, []string{SameLogin, first})
		return ended
	}
	added := repeat("")
	same(t, "accounts", len(p.saved()), 1)
	if _, err := os.Stat(p.file(added.AccountID, "")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder of the one too many is left: %v", err)
	}
	second := p.signedIn("", "b@example.com")
	repeat(second)
	same(t, "login of the second account", p.login(second), "b@example.com")
	same(t, "who that is", p.status(second).Account.Login.Name, "b@example.com")
	p.signedIn(first, "a@example.com") // Its own login again is no problem.
}

func TestTheSameLoginAmongSeveralServices(t *testing.T) {
	p := newPeople(t, slowly)
	p.publishOpenCode()
	signIn := func(account, service, key string, state SignInState) SignInAttempt {
		t.Helper()
		attempt := p.begin(SignInRequest{Account: account, CLI: OpenCode, Service: service, APIKey: key})
		return p.reaches(attempt.ID, state)
	}
	first := signIn("", "example", "", SignInDone).AccountID
	signIn(first, "keys", "k1", SignInDone)
	signIn(first, "openai", "k2", SignInDone)
	for service, key := range map[string]string{"example": "", "keys": "k1", "openai": "k2"} {
		ended := signIn("", service, key, SignInFailed)
		same(t, service+": reason and the account that has it", []string{ended.Reason, ended.SameAs}, []string{SameLogin, first})
	}
	same(t, "accounts", len(p.saved()), 1)

	second := signIn("", "keys", "k3", SignInDone).AccountID
	same(t, "a login of the first account, added to another", signIn(second, "example", "", SignInFailed).SameAs, first)
	signIn(first, "keys", "k4", SignInDone) // The key before is free now.
	signIn("", "keys", "k1", SignInDone)
	same(t, "the second account's key is still taken", signIn("", "keys", "k3", SignInFailed).SameAs, second)
}

func TestANewSignInWaitsForTheOneBefore(t *testing.T) {
	p := newPeople(t, slowly)
	first := p.begin(SignInRequest{CLI: Codex})
	p.reaches(first.ID, WaitingForYou)
	var last SignInAttempt
	for range 3 {
		last = p.begin(SignInRequest{Account: first.AccountID})
	}
	p.reaches(last.ID, WaitingForYou)
	same(t, "reason of the first", p.reaches(first.ID, SignInFailed).Reason, SignInCancelled)
	p.write(first.AccountID, "page", "a@example.com")
	p.reaches(last.ID, SignInDone)
	if _, err := os.Stat(p.file(first.AccountID, "overlap")); err == nil {
		t.Error("two sign-ins ran at once")
	}
	same(t, "accounts", len(p.saved()), 1)
}

func TestSigningInAgainKeepsTheConversation(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.signedIn("", "a@example.com")
	account, _ := p.accounts.account(id)
	workspace := filepath.Join(p.root, "work")
	must(t, os.MkdirAll(workspace, 0o700))
	conn, err := driver.Codex{}.Open(t.Context(), driver.Options{Workspace: workspace,
		Process: p.accounts.Process(Session{ID: "task", Token: "task-token", Account: account, Workspace: workspace})})
	must(t, err)
	listener := clifixture.Listen(t, conn)
	ask := func() string {
		must(t, conn.Send(t.Context(), driver.Message{ID: uuid.NewString(), Text: "Who are you?"}))
		said := listener.Until(driver.Said).Text
		listener.Until(driver.TurnEnded)
		return said
	}
	same(t, "before", ask(), "I am a@example.com")
	p.signedIn(id, "b@example.com")
	same(t, "after", ask(), "I am b@example.com")
	same(t, "the conversation", conn.SessionID(), "T")
	must(t, conn.Close())
}

func TestSigningOut(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.signedIn("", "a@example.com")
	eventually(t, "the models", func() bool { return len(p.status(id).Models) == 1 })
	p.write(id, "thread", "T")
	open := p.begin(SignInRequest{Account: id}) // under way when the owner signs out
	p.reaches(open.ID, WaitingForYou)
	must(t, p.accounts.SignOut(t.Context(), id))
	status := p.status(id)
	same(t, "signed in", status.SignedIn, false)
	same(t, "quota and models", []bool{status.Quota.Known, len(status.Models) > 0}, []bool{false, false})
	same(t, "login", p.login(id), "")
	same(t, "events", p.events("account"), []string{"account.signed_out"})
	if _, err := os.Stat(p.file(id, "thread")); err != nil {
		t.Errorf("the conversations are gone: %v", err)
	}
	// The login is free for another account now, and this one stays.
	p.signedIn("", "a@example.com")
	same(t, "accounts", len(p.saved()), 2)
}

func TestTheHostEndsDuringASignIn(t *testing.T) {
	p := newPeople(t, slowly)
	attempt := p.begin(SignInRequest{CLI: Codex})
	p.reaches(attempt.ID, WaitingForYou)
	p.accounts.Close()
	same(t, "state", p.reaches(attempt.ID, SignInFailed).Reason, SignInCancelled)
	if _, err := p.accounts.SignIn(SignInRequest{Account: attempt.AccountID}); err == nil {
		t.Error("a sign-in began after the end")
	}
	same(t, "accounts", len(p.saved()), 1) // The person can go on after the restart.
}

func TestLoginsStayOutOfWhatPeopleSee(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.signedIn("", "a@example.com")
	data, err := json.Marshal(p.status(id))
	must(t, err)
	if strings.Contains(string(data), `"keys"`) {
		t.Errorf("the digest of the login is there: %s", data)
	}
}
