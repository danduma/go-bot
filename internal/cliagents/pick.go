package cliagents

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"kami/enginebridge"
	"kami/harness/clock"
	"kami/internal/cliagents/driver"
)

// usedUpPercent is where Kami stops choosing an account. The rest would not last for a task.
const usedUpPercent = 95

// Request says who should do some work. What is empty is Kami's choice.
type Request struct {
	CLI     CLI
	Account string   // an id, or a name; it implies the CLI
	Model   string   // limits the choice to accounts that offer it
	Channel bool     // for work that other people can start, which has accounts of its own
	Tried   []string // ids of accounts whose quota ran out during this run
}

// Picked is who does it.
type Picked struct {
	Account Account
	Model   string // as the CLI calls it; empty for its default
}

// NoneUsable says why there is nobody. Its Failure is for people and has one of the codes
// of a driver, or invalid_input if there is no such CLI or account.
type NoneUsable struct {
	Failure   *enginebridge.Error
	ResetsAt  time.Time // when the first account can work again; zero if that is not known
	Available []Account // could do it at once if the request did not rule them out

	ask []refusal // that newer answers of the CLIs could change
}

func (n *NoneUsable) Error() string { return n.Failure.Error() }
func (n *NoneUsable) Unwrap() error { return n.Failure }

// refusal is why one account is passed over.
type refusal struct {
	account Account
	code    string
	why     string
	until   time.Time
}

// Pick chooses the account and model for a task, a helper or a step of a workflow. To move a
// run to another account, ask again with the same request and the account in Tried. Before
// it gives up it asks the CLIs again, because what is known can be old.
func (a *Accounts) Pick(ctx context.Context, r Request) (Picked, error) {
	all, err := a.Status()
	if err != nil {
		return Picked{}, err
	}
	picked, err := pick(all, r, clock.Now())
	none, _ := err.(*NoneUsable)
	if none == nil || len(none.ask) == 0 {
		return picked, err
	}
	var asking sync.WaitGroup
	a.mu.Lock()
	for _, refused := range none.ask {
		asking.Add(1)
		if !a.goLocked(func() {
			defer asking.Done()
			if refused.code == driver.ModelUnavailable {
				a.refreshModels(refused.account)
			} else {
				_, _ = a.Quota(ctx, refused.account.ID) // The last answer stays if this fails.
			}
		}) {
			asking.Done()
		}
	}
	a.mu.Unlock()
	asking.Wait()
	if all, err = a.Status(); err != nil {
		return Picked{}, err
	}
	return pick(all, r, clock.Now())
}

// RanOut marks an account after a run on it failed with driver.QuotaUsedUp, unless the CLI
// already said so in its news. Only that model counts as used up, or the whole account if
// nobody knows which one it was. The next answer about the quota replaces the mark; until is
// zero if nobody knows the time.
func (a *Accounts) RanOut(id, model string, until time.Time) {
	all, err := a.Status()
	if err != nil {
		return
	}
	at := slices.IndexFunc(all, func(s AccountStatus) bool { return s.Account.ID == id })
	if at < 0 {
		return
	}
	now := clock.Now()
	known, _ := offered(all[at], model)
	if all[at].Account.CLI == Claude && known.ID == "default" {
		// The default is an alias; its limit also applies when that model is named.
		words := modelWords(Claude, known)
		for _, candidate := range all[at].Models {
			if candidate.ID != "" && candidate.ID != "default" && within(wordsOf(candidate.ID), words) {
				known = candidate
				break
			}
		}
	}
	if used, _ := spent(all[at], known, false, now); used {
		return
	}
	quota := driver.Quota{Known: true, CheckedAt: now}
	switch {
	case known.ID != "":
		quota.Windows = []driver.Window{{Name: "limit " + known.ID, UsedPercent: 100, ResetsAt: until, Partial: true}}
	case !until.IsZero():
		quota.Windows = []driver.Window{{Name: "limit", UsedPercent: 100, ResetsAt: until}}
		fallthrough
	default:
		quota.Blocked = true
	}
	a.Observe(id, driver.Event{Kind: driver.QuotaChanged, Quota: &quota})
}

// pick takes the first account that can do it, in the owner's order.
func pick(all []AccountStatus, r Request, now time.Time) (Picked, error) {
	wanted, err := r.candidates(all)
	if err != nil {
		return Picked{}, err
	}
	var refusals []refusal
	for _, status := range wanted {
		picked, refused := r.judge(status, now)
		if refused == nil {
			return picked, nil
		}
		refusals = append(refusals, *refused)
	}
	none := &NoneUsable{Failure: &enginebridge.Error{Code: driver.Unavailable}}
	// The reason closest to a working agent counts.
	for _, code := range []string{driver.QuotaUsedUp, driver.ModelUnavailable, driver.SignInNeeded} {
		if slices.ContainsFunc(refusals, func(refused refusal) bool { return refused.code == code }) {
			none.Failure.Code = code
			break
		}
	}
	reasons := []string{}
	for _, refused := range refusals {
		reasons = append(reasons, label(refused.account)+" "+refused.why)
		if !refused.until.IsZero() && (none.ResetsAt.IsZero() || refused.until.Before(none.ResetsAt)) {
			none.ResetsAt = refused.until
		}
		if code := refused.code; code == none.Failure.Code && (code == driver.ModelUnavailable || code == driver.QuotaUsedUp && !slices.Contains(r.Tried, refused.account.ID)) {
			none.ask = append(none.ask, refused)
		}
	}
	if len(reasons) == 0 {
		reasons = []string{"There is no agent account for this"}
	}
	none.Failure.Message = strings.Join(reasons, "; ") + "."
	free, names := Request{Channel: r.Channel, Tried: r.Tried}, []string{}
	for _, status := range all {
		if !free.fits(status.Account) {
			continue
		}
		if _, refused := free.judge(status, now); refused == nil {
			none.Available, names = append(none.Available, status.Account), append(names, label(status.Account))
		}
	}
	if len(names) > 0 {
		none.Failure.Message += " Available now: " + strings.Join(names, ", ") + "."
	}
	return Picked{}, none
}

func label(account Account) string {
	name := string(account.CLI)
	if spec, err := SpecOf(account.CLI); err == nil {
		name = spec.Name
	}
	return fmt.Sprintf("%s %q", name, account.Name)
}

// fits keeps the owner's accounts and those for channels apart, as Environments.Open does.
func (r Request) fits(account Account) bool {
	spec, err := SpecOf(account.CLI)
	return err == nil && account.ForChannels == r.Channel && !(r.Channel && spec.Terminals)
}

// candidates are the accounts that the request leaves.
func (r Request) candidates(all []AccountStatus) ([]AccountStatus, error) {
	invalid := func(format string, values ...any) error {
		return &NoneUsable{Failure: &enginebridge.Error{Code: "invalid_input", Message: fmt.Sprintf(format, values...)}}
	}
	if r.CLI != "" {
		if _, err := SpecOf(r.CLI); err != nil {
			return nil, invalid("%v", err)
		}
	}
	left := []AccountStatus{}
	for _, status := range all {
		if r.fits(status.Account) {
			left = append(left, status)
		}
	}
	if r.Account != "" {
		named := only(left, func(a Account) bool { return a.ID == r.Account })
		if len(named) == 0 {
			named = only(left, func(a Account) bool { return strings.EqualFold(a.Name, r.Account) })
		}
		if len(named) == 0 {
			whose := "the owner's own tasks"
			if r.Channel {
				whose = "tasks from channels"
			}
			return nil, invalid("there is no agent account %q for %s", r.Account, whose)
		}
		left = named
	}
	if r.CLI != "" {
		of := only(left, func(a Account) bool { return a.CLI == r.CLI })
		if r.Account != "" && len(of) == 0 {
			return nil, invalid("%s is not an account of %s", label(left[0].Account), r.CLI)
		}
		left = of
	}
	return left, nil
}

func only(all []AccountStatus, keep func(Account) bool) (kept []AccountStatus) {
	for _, status := range all {
		if keep(status.Account) {
			kept = append(kept, status)
		}
	}
	return kept
}

// judge tells whether an account can do it now.
func (r Request) judge(s AccountStatus, now time.Time) (Picked, *refusal) {
	not := func(code, why string, until time.Time) (Picked, *refusal) {
		return Picked{}, &refusal{account: s.Account, code: code, why: why, until: until}
	}
	if !s.Account.Enabled {
		return not(driver.Unavailable, "is turned off", time.Time{})
	}
	if !s.SignedIn {
		return not(driver.SignInNeeded, "is signed out", time.Time{})
	}
	model, offers := offered(s, r.Model)
	// Before the first list was read, whoever named the CLI or the account knows best.
	if !offers && (len(s.Models) > 0 || r.CLI == "" && r.Account == "") {
		return not(driver.ModelUnavailable, fmt.Sprintf("does not offer the model %q", r.Model), time.Time{})
	}
	used, until := spent(s, model, r.Account != "", now)
	if used || slices.Contains(r.Tried, s.Account.ID) {
		why := "is used up"
		if !until.IsZero() {
			why += " until " + until.UTC().Format("2006-01-02 15:04 MST")
		}
		return not(driver.QuotaUsedUp, why, until)
	}
	if r.Model == "" {
		model.ID = ""
	}
	return Picked{Account: s.Account, Model: model.ID}, nil
}

// offered finds a model in an account's list: the default one if none is asked for. If it is
// not there, only the name that was asked for is known.
func offered(s AccountStatus, asked string) (driver.Model, bool) {
	if asked == "" {
		if at := slices.IndexFunc(s.Models, func(m driver.Model) bool { return m.Default }); at >= 0 {
			return s.Models[at], true
		}
		return driver.Model{}, true
	}
	name := strings.ToLower(asked)
	for _, is := range []func(driver.Model) bool{
		func(m driver.Model) bool { return m.ID == asked },
		func(m driver.Model) bool { return strings.ToLower(m.ID) == name },
		func(m driver.Model) bool { return strings.ToLower(m.Name) == name },
		// OpenCode puts the service in front: openai/gpt-6.1.
		func(m driver.Model) bool { return strings.HasSuffix(strings.ToLower(m.ID), "/"+name) },
	} {
		if at := slices.IndexFunc(s.Models, is); at >= 0 {
			return s.Models[at], true
		}
	}
	// Claude Code lists only short names, such as opus, but takes those of all versions.
	return driver.Model{ID: asked}, s.Account.CLI == Claude && strings.HasPrefix(name, "claude-")
}

// spent tells whether an account has too little left for a model, and until when, if that
// is known. If the owner named the account, it may use the last of a window, and go on for
// money where the vendor allows that.
func spent(s AccountStatus, model driver.Model, named bool, now time.Time) (used bool, until time.Time) {
	limit := float64(usedUpPercent)
	if named {
		limit = 100
	}
	words := modelWords(s.Account.CLI, model)
	var full []driver.Window        // those that count for this model
	account, single := false, false // whether one for all models is full, or one for this kind
	begun, grouped := false, false  // whether a full one began again, and whether this kind has its own
	for _, w := range s.Quota.Windows {
		kinds := kindsOf(s.Account.CLI, w)
		if len(kinds) > 0 {
			if !slices.ContainsFunc(kinds, func(kind []string) bool { return within(kind, words) }) {
				continue
			}
			grouped = true
		}
		if s.Account.CLI == OpenCode && w.Name == "budget" && !s.Quota.Blocked {
			continue // It can be for a part of the use only. A full one for all blocks the account.
		}
		if w.UsedPercent < limit {
			continue
		}
		if !w.ResetsAt.After(s.Quota.CheckedAt) {
			w.ResetsAt = time.Time{} // It was full when it was read, so this says nothing. OpenCode can give 1970.
		} else if !w.ResetsAt.After(now) {
			begun = begun || len(kinds) == 0 && w.UsedPercent >= 100
			continue
		}
		full = append(full, w)
		account, single = account || len(kinds) == 0, single || len(kinds) > 0
	}
	blocked := s.Quota.Blocked
	if begun && !account {
		blocked = false // The window that was the reason is over; see joined.
	}
	if s.Account.CLI == Agy && grouped {
		blocked = false // It only says that every group is full, and this model's group is known.
	}
	if !blocked && !single && (named || !account) {
		return false, time.Time{}
	}
	for _, w := range full {
		if w.ResetsAt.IsZero() {
			return true, time.Time{}
		}
		if w.ResetsAt.After(until) {
			until = w.ResetsAt
		}
	}
	return true, until
}

var between = regexp.MustCompile(`,|&| and | or `)

// kindsOf returns the kinds of models that a window is for, each as words that are in the
// names of its models, or none if it is for all. The kind follows the length of the window:
// "weekly opus", "5h Claude and GPT models". All windows of agy are for groups of models.
func kindsOf(cli CLI, w driver.Window) (kinds [][]string) {
	if !w.Partial && cli != Agy {
		return nil
	}
	_, name, found := strings.Cut(w.Name, " ")
	if !found && w.Partial {
		name = w.Name
	}
	for _, kind := range between.Split(strings.ToLower(name), -1) {
		words := slices.DeleteFunc(wordsOf(kind), func(word string) bool { return word == "all" || word == "model" || word == "models" })
		if len(words) > 0 {
			kinds = append(kinds, words)
		}
	}
	return kinds
}

func modelWords(cli CLI, model driver.Model) []string {
	text := model.ID + " " + model.Name
	if cli == Claude {
		// Only the beginning says which model the default is: "… (currently Opus 5.6) · $4/$20".
		which, _, _ := strings.Cut(model.Description, " · ")
		text += " " + which
	}
	return wordsOf(text)
}

func wordsOf(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func within(some, all []string) bool {
	return !slices.ContainsFunc(some, func(word string) bool { return !slices.Contains(all, word) })
}
