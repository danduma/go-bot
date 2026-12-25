package cliagents

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents/driver"
)

func (p *people) asked(id string) int {
	data, _ := os.ReadFile(p.file(id, "asked"))
	return strings.Count(string(data), "x")
}

// known signs somebody in and waits until the quota was read.
func (p *people) known() string {
	p.t.Helper()
	id := p.signedIn("", "a@example.com")
	eventually(p.t, "the quota", func() bool { return p.status(id).Quota.Known })
	return id
}

// tells is what a CLI says of its limits during a run.
func (p *people) tells(id string, blocked bool, windows ...driver.Window) {
	p.accounts.Observe(id, driver.Event{Kind: driver.QuotaChanged, Quota: &driver.Quota{Known: true, Blocked: blocked, Windows: windows, CheckedAt: time.Now()}})
}

func TestTheQuotaIsReadOnceForAllWhoAsk(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.known()
	same(t, "reads after signing in", p.asked(id), 1)
	if _, err := p.accounts.Quota(t.Context(), id); err != nil || p.asked(id) != 1 {
		t.Errorf("a new answer was read again (%d): %v", p.asked(id), err)
	}
	p.accounts.mu.Lock()
	p.accounts.states[id].quota.CheckedAt = time.Now().Add(-61 * time.Second)
	p.accounts.mu.Unlock()
	p.write(id, "used", "40")
	var together sync.WaitGroup
	for range 5 {
		together.Go(func() {
			if quota, err := p.accounts.Quota(t.Context(), id); err != nil || quota.Windows[0].UsedPercent != 40 {
				t.Errorf("%+v %v", quota, err)
			}
		})
	}
	together.Wait()
	same(t, "reads for five who asked together", p.asked(id), 2)
	p.write(id, "used", "50")
	p.accounts.RunEnded(id)
	eventually(t, "the read after a run", func() bool { return p.status(id).Quota.Windows[0].UsedPercent == 50 })
}

func TestWhatARunTellsAboutTheAccount(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.known()
	later := time.Now().Add(time.Hour)
	tell := func(blocked bool, windows ...driver.Window) { p.tells(id, blocked, windows...) }
	tell(true, driver.Window{Name: "weekly", UsedPercent: 100, ResetsAt: later})
	quota := p.status(id).Quota
	same(t, "windows", len(quota.Windows), 2) // The one of 5 hours is still known.
	same(t, "plan and blocked", []any{quota.Plan, quota.Blocked}, []any{"plus", true})
	tell(false, driver.Window{Name: "5h", UsedPercent: 20, ResetsAt: later})
	same(t, "blocked, after news about the other window", p.status(id).Quota.Blocked, true)
	tell(false, driver.Window{Name: "weekly", UsedPercent: 1, ResetsAt: later})
	same(t, "blocked, after news about this window", p.status(id).Quota.Blocked, false)
	same(t, "events", p.events("quota"), []string{"quota.changed", "quota.changed", "quota.exhausted", "quota.changed", "quota.changed", "quota.reset"})

	ended := func(code string) {
		p.accounts.Observe(id, driver.Event{Kind: driver.TurnEnded, Outcome: driver.Failed, Failure: &enginebridge.Error{Code: code}})
	}
	ended(driver.SignInNeeded)
	same(t, "signed in, after the vendor refused", p.status(id).SignedIn, false)
	p.accounts.Observe(id, driver.Event{Kind: driver.TurnEnded, Outcome: driver.Completed})
	same(t, "signed in, after a turn that worked", p.status(id).SignedIn, true)
	same(t, "news of the login", p.events("signin.n"), []string{"signin.needed"})
	same(t, "news that it works again", p.events("signin.r"), []string{"signin.restored"})

	eventually(t, "the first models", func() bool { return len(p.status(id).Models) == 1 })
	p.accounts.Models.forget(id)
	ended(driver.ModelUnavailable)
	eventually(t, "the models again", func() bool { return len(p.status(id).Models) == 1 })
}

func TestAFailedReadKeepsTheLastAnswer(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.known()
	must(t, os.Remove(p.file(id, "auth.json"))) // as if the vendor had ended the login
	account, _ := p.accounts.account(id)
	quota, err := p.accounts.askQuota(t.Context(), account)
	if codeOf(err) != driver.SignInNeeded || !quota.Known {
		t.Errorf("%+v %v", quota, err)
	}
	_, _ = p.accounts.askQuota(t.Context(), account)
	same(t, "news of the login, once", p.events("signin.n"), []string{"signin.needed"})
	status := p.status(id)
	same(t, "signed in", status.SignedIn, false)
	if status.QuotaError == "" || !status.Quota.Known {
		t.Errorf("%+v", status)
	}
	p.accounts.Models.forget(id)
	if _, err := p.accounts.Models.refresh(t.Context(), account); err == nil {
		t.Error("models without a login")
	}
}

func TestALimitThatBeginsAgain(t *testing.T) {
	timing := slowly
	timing.look = 20 * time.Millisecond
	p := newPeople(t, timing)
	attempt := p.begin(SignInRequest{CLI: Codex})
	p.reaches(attempt.ID, WaitingForYou)
	id := attempt.AccountID
	p.write(id, "used", "100")
	p.write(id, "resets", strconv.FormatInt(time.Now().Unix()+3, 10))
	p.write(id, "page", "a@example.com")
	eventually(t, "used up", func() bool { return p.status(id).Quota.Blocked })
	reads := p.asked(id)
	p.write(id, "used", "0")
	p.write(id, "resets", "4102444800")
	time.Sleep(300 * time.Millisecond)
	same(t, "reads before the time has come", p.asked(id), reads)
	eventually(t, "usable again", func() bool { return !p.status(id).Quota.Blocked })
	same(t, "events", p.events("quota"), []string{"quota.changed", "quota.exhausted", "quota.changed", "quota.reset"})
	time.Sleep(200 * time.Millisecond)
	same(t, "reads after that", p.asked(id), reads+1)
}

func TestALimitThatBeginsAgainAmidNewsOfAnother(t *testing.T) {
	timing := slowly
	timing.look, timing.retry = 200*time.Millisecond, 200*time.Millisecond
	p := newPeople(t, timing)
	id := p.known()
	must(t, os.Remove(p.file(id, "auth.json"))) // The reads fail at first.
	resets, later := time.Now().Add(500*time.Millisecond), time.Now().Add(time.Hour)
	p.tells(id, true, driver.Window{Name: "weekly", UsedPercent: 100, ResetsAt: resets})
	news := func() { p.tells(id, false, driver.Window{Name: "5h", UsedPercent: 20, ResetsAt: later}) }
	for time.Now().Before(resets.Add(-50 * time.Millisecond)) {
		news()
		time.Sleep(5 * time.Millisecond)
	}
	same(t, "reads before the time has come", p.asked(id), 1)
	same(t, "blocked before it", p.status(id).Quota.Blocked, true)
	eventually(t, "a read and another try", func() bool { news(); return p.asked(id) >= 3 })
	quota := p.status(id).Quota
	same(t, "blocked, windows", []any{quota.Blocked, len(quota.Windows)}, []any{false, 1})

	p.write(id, "used", "40")
	p.write(id, "auth.json", "a@example.com")
	eventually(t, "a try that works", func() bool {
		s := p.status(id)
		return s.QuotaError == "" && s.Quota.Windows[0].UsedPercent == 40
	})
	reads := p.asked(id)
	time.Sleep(600 * time.Millisecond)
	same(t, "reads after that", p.asked(id), reads)
}

func TestAFullLimitOfOneModelLeavesTheAccountUsable(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.known()
	later := time.Now().Add(time.Hour)
	opus := driver.Window{Name: "weekly opus", UsedPercent: 100, ResetsAt: later, Partial: true}
	p.tells(id, true, driver.Window{Name: "5h", UsedPercent: 100, ResetsAt: later}, opus)
	p.tells(id, true, opus)
	same(t, "blocked, after news about the model only", p.status(id).Quota.Blocked, true)
	p.tells(id, false, driver.Window{Name: "5h", UsedPercent: 1, ResetsAt: later.Add(5 * time.Hour)})
	quota := p.status(id).Quota
	same(t, "blocked, windows", []any{quota.Blocked, len(quota.Windows)}, []any{false, 2})
	events := p.events("quota")
	same(t, "the last event", events[len(events)-1], "quota.reset")
}

// Used-up credits block an account whose windows still have room.
func TestNewsOfOneModelKeepsTheAccountBlocked(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.known()
	soon, later := time.Now().Add(200*time.Millisecond), time.Now().Add(time.Hour)
	astra := driver.Window{Name: "5h Astra", UsedPercent: 10, ResetsAt: later, Partial: true}
	p.tells(id, true, driver.Window{Name: "5h", UsedPercent: 50, ResetsAt: later})
	p.tells(id, false, astra)
	quota := p.status(id).Quota
	same(t, "blocked, windows", []any{quota.Blocked, len(quota.Windows)}, []any{true, 2})
	same(t, "events", p.events("quota"), []string{"quota.changed", "quota.changed", "quota.exhausted", "quota.changed"})
	p.tells(id, false, driver.Window{Name: "5h", UsedPercent: 50, ResetsAt: later})
	same(t, "blocked, after news about the account", p.status(id).Quota.Blocked, false)

	// A window that was full and has begun again was the reason, unless another is full too.
	full := driver.Window{Name: "5h", UsedPercent: 100, ResetsAt: soon}
	p.tells(id, true, full, driver.Window{Name: "weekly", UsedPercent: 100, ResetsAt: later})
	time.Sleep(time.Until(soon) + time.Millisecond)
	p.tells(id, false, astra)
	same(t, "blocked, with the week still used up", p.status(id).Quota.Blocked, true)
	full.ResetsAt = time.Now().Add(200 * time.Millisecond)
	p.tells(id, true, full, driver.Window{Name: "weekly", UsedPercent: 40, ResetsAt: later})
	time.Sleep(time.Until(full.ResetsAt) + time.Millisecond)
	p.tells(id, false, astra)
	same(t, "blocked, after the full window began again", p.status(id).Quota.Blocked, false)
}

func TestWhoAsksAfterALimitBeganAgainGetsANewAnswer(t *testing.T) {
	p := newPeople(t, slowly)
	id := p.known()
	resets := time.Now().Add(50 * time.Millisecond)
	p.tells(id, true, driver.Window{Name: "weekly", UsedPercent: 100, ResetsAt: resets})
	time.Sleep(time.Until(resets) + time.Millisecond)
	p.tells(id, false, driver.Window{Name: "5h", UsedPercent: 20, ResetsAt: time.Now().Add(time.Hour)})
	quota, err := p.accounts.Quota(t.Context(), id)
	must(t, err)
	same(t, "reads", p.asked(id), 2)
	same(t, "used", quota.Windows[0].UsedPercent, 10)
}

func TestModelsAreReadAgainAfterADay(t *testing.T) {
	timing := slowly
	timing.look, timing.models, timing.retry = 20*time.Millisecond, 400*time.Millisecond, 0
	p := newPeople(t, timing)
	id := p.known()
	eventually(t, "the models", func() bool { return len(p.status(id).Models) == 1 })
	p.accounts.Models.mu.Lock()
	first := p.accounts.Models.read[id]
	p.accounts.Models.mu.Unlock()
	eventually(t, "the next read", func() bool {
		p.accounts.Models.mu.Lock()
		defer p.accounts.Models.mu.Unlock()
		return p.accounts.Models.read[id].After(first)
	})
	same(t, "news, though nothing changed", p.events("models"), []string{"models.changed"})
}
