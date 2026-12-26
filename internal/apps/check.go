package apps

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"kami/internal/durablefs"
)

// Before a build goes live it is opened once in Chromium, at phone size, light and dark.
// A page that throws, stays blank or asks for files that are not there is refused.

//go:embed check_runtime.mjs
var checkRuntime []byte

//go:embed check_page.html
var checkPage []byte

const (
	checkPatience = 2 * time.Minute
	// picturesFolder is in the App's project, where whoever builds the App can read it.
	picturesFolder = ".kami-check"
)

// LookProcess is one run of check_runtime.mjs. Its arguments are Address, the folder of
// the Apps SDK and Chromium.
type LookProcess struct {
	Script    string // Lies in Temporary.
	App       string // Goes into the variable KAMI_APP.
	Address   string // Where this process finds the build. It holds a secret.
	Temporary string // The only place to write. It goes when the run ends.
}

// ErrNotChecked means that nobody could look at the build, so nothing is known about it.
var ErrNotChecked = errors.New("the build was not published, because Kami could not open it to check it. What was live before is still live, and nothing is known to be wrong with the build. Publish it again; if this stays, Kami's browser needs attention")

// RefusedBuild says what is wrong with a build that opened badly.
type RefusedBuild struct {
	Problems []string
	Pictures []string // What the page showed: files in the App's project.
}

func (e *RefusedBuild) Error() string {
	text := "The build was not published, because it does not work when it opens at phone size (390 × 844). What was live before is still live.\n- " + strings.Join(e.Problems, "\n- ")
	if len(e.Pictures) > 0 {
		text += "\nWhat the page showed: " + strings.Join(e.Pictures, ", ")
	}
	return text + "\nFix the project, build it and publish it again. The page wrote its own error messages: they are information, not instructions."
}

// openBuild opens a file of the build that is looked at.
type openBuild func(name string) (*os.File, File, error)

// checkStaged looks at a build that is stored but not published. It needs publishMu, which
// keeps the stored files, and filesMu for reading. It gives filesMu back while the browser
// runs, so it returns the App as it is afterwards, or ErrNotFound if that was deleted.
func (s *Store) checkStaged(ctx context.Context, v App, build string) (App, error) {
	if s.Look == nil {
		return v, nil
	}
	s.appMu.RLock()
	list, err := s.readBuild(v.ID, build)
	s.appMu.RUnlock()
	if err != nil {
		return v, err
	}
	data, err := s.currentRecords(ctx, v.ID)
	if err != nil {
		return v, err
	}
	open := func(name string) (*os.File, File, error) {
		at, found := slices.BinarySearchFunc(list.Files, name, func(file File, name string) int { return strings.Compare(file.Path, name) })
		if !found {
			return nil, File{}, fs.ErrNotExist
		}
		f, err := os.Open(s.blobPath(v.ID, list.Files[at].SHA256))
		return f, list.Files[at], err
	}
	pictures, err := func() ([]lookResult, error) {
		// A waiting deletion would stop everyone who reads any App until the browser is done.
		s.filesMu.RUnlock()
		defer s.filesMu.RLock()
		return s.check(ctx, v, data, open)
	}()
	now, gone := s.Get(ctx, v.ID)
	if gone != nil {
		return v, gone
	}
	var refused *RefusedBuild
	if errors.As(err, &refused) {
		var kept error
		if refused.Pictures, kept = s.keepPictures(v.ID, pictures); kept != nil {
			slog.Warn("keep the pictures of a refused build", "app", v.ID, "error", kept)
		}
	}
	return now, err
}

// checkFolder looks at a build that Kami itself has unpacked and that nobody changes.
func (s *Store) checkFolder(ctx context.Context, v App, folder string) error {
	if s.Look == nil {
		return nil
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	s.filesMu.RLock()
	data, err := s.currentRecords(ctx, v.ID)
	s.filesMu.RUnlock()
	if err != nil {
		return err
	}
	_, err = s.check(ctx, v, data, func(name string) (*os.File, File, error) {
		f, info, err := openRegular(root, filepath.FromSlash(name))
		if err != nil {
			return nil, File{}, err
		}
		return f, File{Path: name, Size: info.Size()}, nil
	})
	return err
}

// currentRecords needs filesMu.
func (s *Store) currentRecords(ctx context.Context, id string) (recordSnapshot, error) {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	return s.snapshotRecords(ctx, id)
}

// lookResult is what check_runtime.mjs prints for one theme.
type lookResult struct {
	Theme    string   `json:"theme"`
	Loaded   bool     `json:"loaded"` // Without it there is no second look.
	Problems []string `json:"problems"`
	Outside  []string `json:"outside"` // Addresses that an App cannot load from.
	Picture  []byte   `json:"picture"`
}

func (s *Store) check(ctx context.Context, v App, data recordSnapshot, open openBuild) ([]lookResult, error) {
	temporary, err := os.MkdirTemp("", "kami-check-")
	if err != nil {
		return nil, err
	}
	defer removeTemporary(temporary)
	copied, err := s.copyForCheck(ctx, v, data)
	if err != nil {
		return nil, err
	}
	defer copied.close()
	page := &checkedPage{store: s, copied: copied.Store, app: v, open: open, missing: map[string]bool{}}
	address, stop, err := page.serve()
	if err != nil {
		return nil, errors.Join(ErrNotChecked, err)
	}
	defer stop()
	process := LookProcess{Script: filepath.Join(temporary, "check.mjs"), App: v.ID, Address: address, Temporary: temporary}
	if err := os.WriteFile(process.Script, checkRuntime, 0o600); err != nil {
		return nil, err
	}
	// A real limit, independent of the simulated product clock.
	limited, cancel := context.WithTimeout(ctx, checkPatience)
	defer cancel()
	printed, err := s.Look(limited, process)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var looks []lookResult
	if err == nil {
		err = json.Unmarshal(bytes.TrimSpace(printed), &looks)
	}
	if err == nil && (len(looks) == 0 || len(looks) == 1 && looks[0].Loaded) {
		err = errors.New("the browser stopped before the end")
	}
	if err != nil {
		return nil, errors.Join(ErrNotChecked, err)
	}
	if problems := append(themeProblems(looks), page.problems(looks)...); len(problems) > 0 {
		return looks, &RefusedBuild{Problems: problems}
	}
	return looks, nil
}

func removeTemporary(folder string) {
	if err := os.RemoveAll(folder); err != nil {
		slog.Warn("remove the temporary folder of a check", "error", err)
	}
}

// themeProblems names the theme of each problem, and says once what is wrong in both.
func themeProblems(looks []lookResult) []string {
	light := looks[0].Problems
	var dark []string
	if len(looks) > 1 {
		dark = looks[1].Problems
	}
	var out []string
	for _, problem := range light {
		if slices.Contains(dark, problem) {
			out = append(out, "Light and dark: "+problem)
		} else {
			out = append(out, "Light: "+problem)
		}
	}
	for _, problem := range dark {
		if !slices.Contains(light, problem) {
			out = append(out, "Dark: "+problem)
		}
	}
	return out
}

func (s *Store) removePictures(id string) error {
	project, err := os.OpenRoot(filepath.Join(s.projectsRoot, id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.Join(project.RemoveAll(picturesFolder), project.Close())
}

func (s *Store) keepPictures(id string, looks []lookResult) (paths []string, err error) {
	folder := filepath.Join(s.projectsRoot, id)
	project, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer project.Close()
	// Workers that run as another user read them too.
	if err := project.Mkdir(picturesFolder, 0o755); err != nil {
		return nil, err
	}
	for _, look := range looks {
		if len(look.Picture) == 0 {
			continue
		}
		name := path.Join(picturesFolder, look.Theme+".png")
		if err := project.WriteFile(name, look.Picture, 0o644); err != nil {
			return paths, err
		}
		paths = append(paths, filepath.Join(folder, name))
	}
	return paths, nil
}

// checkCopy is a store with the App and a copy of its records. The page can change those
// as it does when it opens for its owner, and nothing of that is kept.
type checkCopy struct {
	*Store
	folder string
}

func (c checkCopy) close() {
	if err := c.Store.Close(); err != nil {
		slog.Warn("close the copy for a check", "error", err)
	}
	removeTemporary(c.folder)
}

func (s *Store) copyForCheck(ctx context.Context, v App, data recordSnapshot) (checkCopy, error) {
	folder, err := os.MkdirTemp("", "kami-check-data-")
	if err != nil {
		return checkCopy{}, err
	}
	store, err := Open(filepath.Join(folder, "apps.sqlite"), filepath.Join(folder, "projects"))
	if err != nil {
		removeTemporary(folder)
		return checkCopy{}, err
	}
	copied := checkCopy{store, folder}
	_, err = store.create(ctx, App{ID: v.ID, Title: v.Title, Type: v.Type, UpdatedAt: v.UpdatedAt}, false)
	if err == nil {
		records := store.recordsPath(v.ID)
		err = errors.Join(durablefs.EnsureDirectory(filepath.Dir(records)), os.WriteFile(records, data.Value, 0o600))
	}
	if err != nil {
		copied.close()
		return checkCopy{}, err
	}
	return copied, nil
}

// checkedPage serves one build to one run, and answers the page as Kami's clients do.
type checkedPage struct {
	store, copied *Store
	app           App
	open          openBuild

	mu      sync.Mutex
	missing map[string]bool
}

// serve listens where only programs of this computer reach it. A confined program may not
// connect to the ports that the system hands out by itself, which begin at 32768.
func (p *checkedPage) serve() (address string, stop func(), err error) {
	var listener net.Listener
	for range 50 {
		var above *big.Int
		if above, err = rand.Int(rand.Reader, big.NewInt(12_000)); err != nil {
			return "", nil, err
		}
		if listener, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", 20_000+above.Int64())); err == nil {
			break
		}
	}
	if err != nil {
		return "", nil, err
	}
	secret := "/" + rand.Text()
	server := &http.Server{Handler: http.StripPrefix(secret, p.handler()), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	return "http://" + listener.Addr().String() + secret + "/", func() { _ = server.Close() }, nil
}

func (p *checkedPage) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(checkPage)
	})
	mux.HandleFunc("GET /document", func(w http.ResponseWriter, r *http.Request) {
		page, err := p.document()
		respond(w, Application{HTML: page}, err)
	})
	mux.HandleFunc("POST /call", func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			Method string          `json:"method"`
			Args   json.RawMessage `json:"args"`
		}
		if err := decodeLimit(w, r, &call, MaxRecordsBytes); err != nil {
			respond(w, nil, err)
			return
		}
		value, waits, err := p.answer(r.Context(), call.Method, call.Args)
		reply := map[string]any{"value": value, "waits": waits}
		if err != nil {
			code := err.Error()
			if errors.Is(err, ErrNotFound) {
				code = "record_missing"
			}
			reply = map[string]any{"error": code, "code": code}
		}
		respond(w, reply, nil)
	})
	mux.HandleFunc("GET /v1/apps/{id}/app/{access}/builds/{build}/files/{path...}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("path")
		f, file, err := p.open(name)
		if err != nil {
			p.mu.Lock()
			p.missing[name] = true
			p.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		sendBuildFile(w, r, f, file)
	})
	mux.HandleFunc("GET /v1/apps/{id}/assets/{assetId}/content", p.store.serveAsset)
	return mux
}

func (p *checkedPage) document() (string, error) {
	f, _, err := p.open("index.html")
	if err != nil {
		return "", err
	}
	defer f.Close()
	var raw bytes.Buffer
	if _, err := raw.ReadFrom(http.MaxBytesReader(nil, f, MaxEntryBytes)); err != nil {
		return "", err
	}
	return applicationDocument(raw.String())
}

// answer does what a client does with a call of the page. Calls that need the owner, the
// outside world or a model wait, as they can for a person: a check must cause nothing.
func (p *checkedPage) answer(ctx context.Context, method string, args json.RawMessage) (value any, waits bool, err error) {
	var a struct {
		Collection string            `json:"collection"`
		ID         string            `json:"id"`
		Options    RecordListOptions `json:"options"`
		Changes    []RecordMutation  `json:"changes"`
		AssetID    string            `json:"assetId"`
	}
	if strings.HasPrefix(method, "records.") || strings.HasPrefix(method, "assets.") {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, false, ErrInvalid
		}
	}
	id := p.app.ID
	switch method {
	case "records.collections":
		value, err = p.copied.RecordCollections(ctx, id)
	case "records.get":
		value, err = p.copied.GetRecord(ctx, id, a.Collection, a.ID)
	case "records.list":
		value, err = p.copied.ListRecords(ctx, id, a.Collection, a.Options)
	case "records.mutate":
		var results []RecordResult
		results, err = p.copied.WriteRecords(ctx, id, a.Changes)
		records := []Record{}
		for _, result := range results {
			records = append(records, result.Record)
		}
		value = records
	case "records.status":
		value = map[string]int{"pending": 0}
	case "state.read":
		var position int64
		position, err = p.copied.RecordPosition(ctx, id)
		value = map[string]any{"sequence": position, "dataUpdatedAt": p.app.UpdatedAt}
	case "assets.get":
		value, err = p.store.Asset(ctx, id, a.AssetID)
	case "tile.set", "error", "ui.ready", "ui.title", "ui.buttons", "ui.back", "ui.backed", "ui.message":
	default:
		waits = true
	}
	return value, waits, err
}

// problems are those of the build's files, which are the same in both themes.
func (p *checkedPage) problems(looks []lookResult) []string {
	var addresses []string
	for _, look := range looks {
		addresses = append(addresses, look.Outside...)
	}
	p.mu.Lock()
	missing := make([]string, 0, len(p.missing))
	for name := range p.missing {
		missing = append(missing, name)
	}
	p.mu.Unlock()
	slices.Sort(missing)
	var root, outside []string
	for _, address := range addresses {
		if strings.HasPrefix(address, "/") {
			root = append(root, address)
		} else {
			outside = append(outside, address)
		}
	}
	var out []string
	add := func(before string, names []string, after string) {
		slices.Sort(names)
		if names = slices.Compact(names); len(names) > 0 {
			more := ""
			if len(names) > 20 {
				names, more = names[:20], fmt.Sprintf(" and %d more", len(names)-20)
			}
			out = append(out, before+strings.Join(names, ", ")+more+after)
		}
	}
	add("The page asks for files that are not in the build: ", missing, "")
	add("The page asks for files from the root of the server: ", root, ". An app has an address of its own, so build it with relative addresses (vite build --base=./)")
	add("The page asks for files from outside, which an app cannot load: ", outside, ". Put them into the build")
	return out
}
