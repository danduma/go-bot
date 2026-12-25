package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/approvals"
	"kami/internal/board"
	"kami/internal/hostruntime"
	"kami/internal/sessionmeta"
	"kami/internal/topics"
)

// forgetKind names the approval for forgetting something for good.
const forgetKind = "memory.forget"

const forgetTitle = "Forget this for good?"

// cliForgetter is the engine of the CLI tasks, whose sessions keep their own copies.
type cliForgetter interface {
	// MatchSessions lists the tasks that hold a text for which match is true.
	MatchSessions(ctx context.Context, match func(text string) bool) ([]string, error)
	// ForgetSessions deletes the copies of these tasks. Pending ones follow when their
	// running turn ends, and cannot be used for another one.
	ForgetSessions(ctx context.Context, handles []string) (removed, pending []string, err error)
}

// forgetting takes a fact out of everything that Kami reads. The owner first sees the
// exact text on an approval card. Their own view of the chats stays as it is.
type forgetting struct {
	root   string
	folder *memory.Folder
	chats  *sessionformat.ForgottenStore
	native *hostruntime.NativeHost
	topics *topics.Service
	claim  sessionformat.OwnerClaim
	desk   *approvals.Service
	pages  *board.Store
	// background gives nil until the background Agent is set up.
	background func() *backgroundService
	main       func() string       // the chat for requests of work that the owner does not see
	cli        func() cliForgetter // nil or gives nil without CLI agents
	// changed tells that notes have changed.
	changed func()

	mu sync.Mutex // one card at a time is made, revised or carried out
}

// forgetScope is the payload of the approval: what the card showed. The approvals
// delete it, with the text of the card, when it has been used.
type forgetScope struct {
	Path    string   `json:"path,omitempty"`
	Phrases []string `json:"phrases,omitempty"`
	// Chats are the phrases to look for in chats. For a whole note they are its sentences.
	Chats []string         `json:"chats,omitempty"`
	Notes []memory.NoteCut `json:"notes,omitempty"`
	// Pages are the cuts of goals, ideas, posts and the owner's own descriptions.
	Pages []memory.NoteCut `json:"pages,omitempty"`
	// Plans are the cuts of what the background Agent has arranged to do.
	Plans []memory.NoteCut `json:"plans,omitempty"`
}

// about tells whether two requests are about the same fact, so that the second one
// corrects the first instead of adding to it. Two facts in one note, or one fact in two
// notes, are two requests: the new card would not remove what the older one shows.
func (s forgetScope) about(other forgetScope) bool {
	if s.Path != other.Path && s.Path != "" && other.Path != "" {
		return false
	}
	if len(s.Phrases) == 0 || len(other.Phrases) == 0 {
		return len(s.Phrases) == len(other.Phrases) && s.Path == other.Path
	}
	return covers(s.Phrases, other.Phrases) || covers(other.Phrases, s.Phrases)
}

// covers tells whether each of the phrases is a longer or shorter form of one of all.
func covers(all, phrases []string) bool {
	return !slices.ContainsFunc(phrases, func(a string) bool {
		return !slices.ContainsFunc(all, func(b string) bool {
			a, b := strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
			return a != "" && b != "" && (strings.Contains(a, b) || strings.Contains(b, a))
		})
	})
}

type forgetFound struct {
	chats, messages int
	tasks           []string
	lines           []string // of the card
	problem         error    // what could not be looked at
}

func (f *forgetting) register() { f.desk.RegisterPrivate(forgetKind, f.apply) }

// ask is the forget action of the memory tool. The answer has no text of what was
// found, or the chat would hold it once more.
func (f *forgetting) ask(ctx context.Context, origin approvals.Origin, path string, phrases []string) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if origin.Chat == "" && f.main != nil {
		origin = approvals.Origin{Chat: f.main()}
	}
	request, found, err := f.request(ctx, origin, forgetScope{Path: path, Phrases: phrases})
	if err != nil {
		return nil, err
	}
	if request == nil {
		return map[string]string{"result": "Nothing was found, neither in the notes and pages nor in the chats. Other words may find it."}, nil
	}
	return map[string]any{"result": approvals.WaitText, "chats": found.chats, "tasks": len(found.tasks)}, nil
}

// request looks for the fact and shows the owner what would go. It gives nil if there
// is nothing. A request that waits in the same chat for the same fact gets the new card.
func (f *forgetting) request(ctx context.Context, origin approvals.Origin, scope forgetScope) (*approvals.Request, forgetFound, error) {
	var found forgetFound
	var err error
	var problem error // One broken file must not keep the rest from being forgotten.
	if scope.Notes, problem = f.folder.PreviewForget(scope.Path, scope.Phrases); problem != nil && (len(scope.Phrases) == 0 || errors.Is(problem, os.ErrNotExist)) {
		return nil, found, problem
	}
	if scope.Chats = scope.Phrases; len(scope.Phrases) == 0 {
		for _, note := range scope.Notes {
			scope.Chats = append(scope.Chats, memory.Facts(strings.Join(note.Texts, "\n"))...)
		}
	}
	scope.Pages, scope.Plans = f.previewPages(scope.Chats)
	found = f.find(ctx, scope.Chats)
	found.problem = errors.Join(problem, found.problem)
	if ctx.Err() != nil {
		return nil, found, ctx.Err()
	}
	if len(scope.Notes) == 0 && len(scope.Pages) == 0 && len(scope.Plans) == 0 && found.messages == 0 && len(found.tasks) == 0 {
		return nil, found, found.problem
	}
	payload, err := json.Marshal(scope)
	if err != nil {
		return nil, found, err
	}
	card := approvals.Card{Title: forgetTitle, Detail: forgetDetail(scope, found), Payload: payload}
	waiting, err := f.desk.WaitingIn(origin.Chat)
	if err != nil {
		return nil, found, err
	}
	for _, r := range waiting {
		var old forgetScope
		if r.Kind != forgetKind || json.Unmarshal(r.Payload, &old) != nil || !scope.about(old) {
			continue
		}
		revised, err := f.desk.Revise(r.ID, r.Hash, card)
		if errors.Is(err, approvals.ErrAnswered) || errors.Is(err, approvals.ErrChanged) {
			break // The owner was faster. What is left gets its own card.
		}
		return &revised, found, err
	}
	created, err := f.desk.Create(approvals.Draft{Kind: forgetKind, Origin: origin, Card: card})
	return &created, found, err
}

// find looks through all chats and tasks and changes nothing.
func (f *forgetting) find(ctx context.Context, words []string) (found forgetFound) {
	phrases, err := memory.NewPhrases(words)
	if err != nil {
		return found // A note without a sentence to look for.
	}
	found.problem = f.eachChat(ctx, func(chat forgetChat) error {
		matches, err := f.chats.Find(chat.id, chat.read, phrases)
		if err != nil || len(matches) == 0 {
			return err
		}
		found.chats++
		found.messages += len(matches)
		name := f.name(chat.id)
		for _, match := range matches {
			found.lines = append(found.lines, name+", "+match.Kind+": "+strings.TrimSpace(match.Text))
		}
		return nil
	})
	if cli := f.engine(); cli != nil {
		found.tasks, err = cli.MatchSessions(ctx, phrases.In)
		found.problem = errors.Join(found.problem, err)
	}
	return found
}

func (f *forgetting) engine() cliForgetter {
	if f.cli == nil {
		return nil
	}
	return f.cli()
}

// name is what the owner calls a chat, or what it is if they never see it.
func (f *forgetting) name(id string) string {
	if meta, err := sessionmeta.Read(f.root, id); err == nil && meta.OwnerScope == "personal" && f.native.ReadTitle != nil {
		if _, err := findHostSession(context.Background(), f.root, id); err == nil {
			if title := f.native.ReadTitle(id); title != "" {
				return title
			}
		}
	}
	return "Other work"
}

type forgetChat struct {
	id   string
	read func() ([]sessionformat.Event, error)
}

// eachChat visits every journal of the account: the owner's chats, also archived ones,
// the background Agent, helpers and channels. One that cannot be read does not keep the
// others from being visited, and is in the error.
func (f *forgetting) eachChat(ctx context.Context, visit func(forgetChat) error) error {
	logs := []string{sessionLogRoot(f.root)}
	channels, err := os.ReadDir(filepath.Join(f.root, ".dsh", "channels"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, channel := range channels {
		if channel.IsDir() {
			logs = append(logs, filepath.Join(f.root, ".dsh", "channels", channel.Name(), "sessions"))
		}
	}
	var problems []error
	for _, folder := range logs {
		chats, err := hostSessionCandidates(ctx, folder)
		if err != nil {
			return err
		}
		for _, chat := range chats {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			err := visit(forgetChat{chat.id, func() ([]sessionformat.Event, error) {
				header, err := sessionformat.ReadProjectHeader(ctx, folder, chat.project, chat.id)
				if err != nil {
					return nil, err
				}
				artifact, err := sessionformat.FileStore{Root: folder, ProjectCWD: header.CWD}.ReadArtifact(ctx, chat.id)
				return artifact.Events, err
			}})
			if err != nil && !errors.Is(err, os.ErrNotExist) { // It may have been deleted just now.
				problems = append(problems, fmt.Errorf("chat %s: %w", chat.id, err))
			}
		}
	}
	return errors.Join(problems...)
}

// previewPages gives what would go from the pages and from the background Agent's plans.
func (f *forgetting) previewPages(words []string) (pages, plans []memory.NoteCut) {
	phrases, err := memory.NewPhrases(words)
	if err != nil {
		return nil, nil // A note without a sentence to look for.
	}
	if background := f.background(); background != nil {
		plans = background.service.PreviewForget(phrases)
	}
	return f.pages.PreviewForget(phrases), plans
}

// applyPages counts what went. Text that was added after apply looked is not removed
// and is in the error.
func (f *forgetting) applyPages(scope forgetScope) (removed int, err error) {
	phrases, none := memory.NewPhrases(scope.Chats)
	if none != nil {
		return 0, nil
	}
	background := f.background()
	if background != nil {
		background.cuts.add(phrases)
	}
	pages, err := f.pages.ForgetApproved(phrases, scope.Pages)
	if err != nil {
		err = fmt.Errorf("the pages: %w", err)
	}
	if background == nil {
		return len(pages), err
	}
	plans, planErr := background.service.ForgetApproved(phrases, scope.Plans)
	if planErr != nil {
		err = errors.Join(err, fmt.Errorf("the background plans: %w", planErr))
	}
	return len(pages) + len(plans), err
}

// apply carries out an approved request. Notes, pages and plans come first, because only
// they can have changed so much that the owner has to look again.
func (f *forgetting) apply(ctx context.Context, r approvals.Request) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var scope forgetScope
	if err := json.Unmarshal(r.Payload, &scope); err != nil {
		return "", errors.Join(approvals.ErrNotMade, err)
	}
	var notes memory.Forgotten
	var err error
	if pages, plans := f.previewPages(scope.Chats); memory.Approved(pages, scope.Pages) && memory.Approved(plans, scope.Plans) {
		notes, err = f.folder.ForgetApproved(ctx, scope.Path, scope.Phrases, scope.Notes)
	} else {
		err = memory.ErrChanged
	}
	if errors.Is(err, memory.ErrChanged) {
		if _, _, err := f.request(ctx, r.Origin, forgetScope{Path: scope.Path, Phrases: scope.Phrases}); err != nil {
			return "", fmt.Errorf("%w: the notes or pages changed since the card was shown: %w", approvals.ErrNotMade, f.clean(scope, err))
		}
		return "", fmt.Errorf("%w: the notes or pages changed since the card was shown, so a new card shows what would go now", approvals.ErrNotMade)
	}
	pages, pagesErr := f.applyPages(scope)
	if len(notes.Paths)+pages > 0 && f.changed != nil {
		f.changed()
	}
	chats, pending, rest := f.applyChats(ctx, scope.Chats)
	err = f.clean(scope, errors.Join(err, pagesErr, rest))
	result := forgetResult(len(notes.Paths), pages, chats, pending, err)
	if err != nil {
		slog.Error("memory.forget.incomplete", "error", err)
		return "", errors.New(result)
	}
	return result, nil
}

// applyChats goes on after a problem, so that as little as possible is left.
func (f *forgetting) applyChats(ctx context.Context, words []string) (chats, pending int, err error) {
	phrases, none := memory.NewPhrases(words)
	if none != nil {
		return 0, 0, nil
	}
	err = f.eachChat(ctx, func(chat forgetChat) error {
		// Also a chat without a match: it can be writing the fact at this moment.
		matches, err := f.chats.Forget(chat.id, chat.read, phrases)
		if len(matches) > 0 {
			chats++
		}
		for _, match := range matches {
			if match.Kind == sessionformat.ForgottenTitle {
				err = errors.Join(err, f.retitle(ctx, chat.id, match.Text, phrases))
			}
		}
		return err
	})
	if cli := f.engine(); cli != nil {
		tasks, cliErr := cli.MatchSessions(ctx, phrases.In)
		if len(tasks) > 0 {
			var left []string
			var forgetErr error
			_, left, forgetErr = cli.ForgetSessions(ctx, tasks)
			pending, cliErr = len(left), errors.Join(cliErr, forgetErr)
		}
		err = errors.Join(err, cliErr)
	}
	return chats, pending, err
}

// retitle gives a chat a name without the fact, since the model sees names too. The
// name of a topic is the owner's own and stays.
func (f *forgetting) retitle(ctx context.Context, id, title string, phrases memory.Phrases) error {
	if _, ok := primaryTopic(f.topics, id); ok || f.native.IsMainSession(id) {
		return nil
	}
	if _, err := findHostSession(ctx, f.root, id); errors.Is(err, os.ErrNotExist) {
		return nil // Nobody sees the name of a helper or of a channel's chat.
	}
	rest, _ := phrases.Cut(title)
	if rest = strings.TrimSpace(rest); rest == "" {
		rest = "Chat"
	}
	if err := (topicChats{native: f.native, root: f.root, claim: f.claim}).EnsureTopicChat(ctx, id, rest, ""); err != nil {
		return fmt.Errorf("rename chat %s: %w", id, err)
	}
	return nil
}

// clean keeps the fact out of an error, which can name a note by its path.
func (f *forgetting) clean(scope forgetScope, err error) error {
	if err == nil {
		return nil
	}
	phrases, none := memory.NewPhrases(append(slices.Clone(scope.Phrases), scope.Chats...))
	if none != nil {
		return err
	}
	if rest, removed := phrases.Cut(err.Error()); len(removed) > 0 {
		if rest = strings.TrimSpace(rest); rest == "" {
			rest = "a file could not be read or written"
		}
		return errors.New(rest)
	}
	return err
}

func forgetDetail(scope forgetScope, found forgetFound) string {
	var out strings.Builder
	if len(scope.Phrases) > 0 {
		out.WriteString("Everything that says: " + strings.Join(scope.Phrases, " | ") + "\n\n")
	}
	if len(scope.Notes) > 0 {
		out.WriteString("Removed from the notes for good, and from their index and log:\n")
		for _, note := range scope.Notes {
			writeCut(&out, note.Path, " (the whole note)", note)
		}
	}
	if len(scope.Pages) > 0 {
		out.WriteString("\nRemoved for good from your goals, ideas and feed, and from what you wrote about them:\n")
		for _, row := range scope.Pages {
			writeCut(&out, row.Title, " (all of it)", row)
		}
	}
	if len(scope.Plans) > 0 {
		out.WriteString("\nRemoved for good from what Kami plans to do in the background:\n")
		for _, row := range scope.Plans {
			writeCut(&out, row.Title, " (all of it)", row)
		}
	}
	if len(found.lines) > 0 {
		out.WriteString("\nNo longer visible to Kami in the chats. You still see them. This includes what is said there until you allow it:\n\n")
		for _, line := range found.lines {
			out.WriteString("- " + line + "\n")
		}
	}
	if len(found.tasks) > 0 {
		out.WriteString(fmt.Sprintf("\nThe agents' own copies of %d tasks are deleted. The files they made stay.\n", len(found.tasks)))
	}
	if found.problem != nil {
		out.WriteString("\nCould not be looked at: " + found.problem.Error() + "\n")
	}
	return strings.TrimSpace(out.String())
}

func writeCut(out *strings.Builder, name, whole string, cut memory.NoteCut) {
	if cut.Whole {
		name += whole
	}
	out.WriteString("\n" + name + "\n")
	for _, text := range cut.Texts {
		out.WriteString("- " + strings.TrimSpace(text) + "\n")
	}
}

func forgetResult(notes, pages, chats, pending int, left error) string {
	text := fmt.Sprintf("Removed from %d notes and hidden from Kami in %d chats.", notes, chats)
	if pages > 0 {
		text += fmt.Sprintf(" Also removed from %d goals, ideas, posts, descriptions or plans.", pages)
	}
	if pending > 0 {
		text += fmt.Sprintf(" The copies of %d running tasks go when their turn ends.", pending)
	}
	if left != nil {
		text += " Not finished: " + left.Error()
	}
	return text
}

// forgetOutcome tells the chat what came of it without saying what it was.
func forgetOutcome(r approvals.Request) string {
	var what string
	switch {
	case r.AnsweredBy == approvals.ByWithdrawal:
		what = "The request to forget something was withdrawn. Nothing was removed."
	case r.State == approvals.Refused:
		what = "The user decided not to forget it. Nothing was removed."
	case r.State == approvals.Done:
		what = "The user allowed it, and it is forgotten. Do not guess what it was or ask about it."
	case r.State == approvals.Failed:
		what = "The user allowed it, but nothing was removed."
	default:
		what = "The user allowed it, but it may be only partly done. Say so. Asking to forget it again finishes the rest."
	}
	if r.Outcome != "" {
		what += "\n\n" + r.Outcome
	}
	return what
}
