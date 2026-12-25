//go:build sim

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	"kami/harness/clock"
	"kami/harness/tools"
	"kami/internal/connectors"
	"kami/internal/connectors/asof"
	"kami/internal/localstate"
)

// simPresent is "off" for a run that must not learn anything from later than
// its own time. Today's internet knows how the simulated days went on.
const simPresent = "KAMI_SIM_PRESENT"

// present is what a run can reach of the real today. The file about it stays
// with the run, so that a result can be checked for it, and a run that began
// without the internet never gets it back.
type present struct{ closed bool }

const everything = "everything"

const conditionsFile = "conditions.json"

func openPresent(state string) (*present, error) {
	path := filepath.Join(state, conditionsFile)
	var said struct {
		Present   string   `json:"present"`
		Off       []string `json:"off"`
		Reachable []string `json:"reachable"`
		// Sealed runs cannot know anything of today: they were closed from the
		// start, and the system itself refuses other addresses.
		Sealed bool `json:"sealed"`
	}
	raw, err := os.ReadFile(path)
	first := errors.Is(err, os.ErrNotExist)
	if err == nil {
		err = json.Unmarshal(raw, &said)
	}
	if err != nil && !first {
		return nil, fmt.Errorf("read the conditions of this simulation: %w", err)
	}
	p := &present{closed: said.Present == "off" || os.Getenv(simPresent) == "off"}
	said.Present, said.Off, said.Reachable = "on", []string{}, []string{everything}
	if p.closed {
		said.Present = "off"
		said.Off = []string{"web_search", "web_fetch", "tools that a model runs at its provider"}
		if err := json.Unmarshal([]byte(os.Getenv("KAMI_SIM_REACHABLE")), &said.Reachable); err != nil {
			return nil, fmt.Errorf("say in KAMI_SIM_REACHABLE what the system lets this Host reach: %w", err)
		}
		if !slices.Contains(said.Reachable, everything) {
			said.Off = append(said.Off, "every other address")
		}
	}
	said.Sealed = (first || said.Sealed) && p.closed && !slices.Contains(said.Reachable, everything)
	if raw, err = json.Marshal(said); err == nil {
		err = localstate.WritePrivate(path, raw)
	}
	if err != nil {
		return nil, fmt.Errorf("save the conditions of this simulation: %w", err)
	}
	return p, nil
}

// web leaves out the tools, so that the model does not try them in vain. The
// driver also has the system refuse every address but those that a run needs.
func (s *simulation) web(fetch tools.WebFetcher, search tools.WebSearcher) (tools.WebFetcher, tools.WebSearcher) {
	if s.present.closed {
		return nil, nil
	}
	return fetch, search
}

// only refuses requests in which a model gets tools that run at its provider,
// such as the provider's own web search.
func (p *present) only(next http.RoundTripper) http.RoundTripper {
	if !p.closed {
		return next
	}
	return ownTools{next}
}

type ownTools struct{ next http.RoundTripper }

func (t ownTools) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body == nil {
		return t.next.RoundTrip(r) // The record refuses it.
	}
	raw, err := io.ReadAll(r.Body)
	if err = errors.Join(err, r.Body.Close()); err != nil {
		return nil, err
	}
	var body struct {
		Tools []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("look for a provider's own tools: %w", err)
	}
	for _, tool := range body.Tools {
		if !slices.Contains([]string{"", "function", "custom", "namespace"}, tool.Type) {
			return nil, fmt.Errorf("the model would get %s %s, which runs at its provider and sees today's internet", tool.Type, tool.Name)
		}
	}
	r = r.Clone(r.Context())
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return t.next.RoundTrip(r)
}

// ---- the owner's saved mail and calendar

// simInbox is a file of the driver's, which stays with the run.
type simInbox struct {
	Archive string `json:"archive"`
	Stored  string `json:"stored"`
	// Google takes the place of the real one in tests, on this computer.
	Google string `json:"google"`

	gate   *asof.Gate
	signIn *connectors.SavedSignIn
}

func openSimInbox(state string) (*simInbox, error) {
	in := &simInbox{}
	raw, err := os.ReadFile(filepath.Join(state, "inbox.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, in)
	}
	if err != nil {
		return nil, fmt.Errorf("read which saved account to use: %w", err)
	}
	// Like the model's key, the sign-in goes into the Host's own store.
	path := filepath.Join(state, "sign-in.json")
	if raw, err = os.ReadFile(path); err == nil {
		in.signIn = &connectors.SavedSignIn{}
		err = errors.Join(json.Unmarshal(raw, in.signIn), os.Remove(path))
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the saved sign-in: %w", err)
	}
	google := http.RoundTripper(http.DefaultTransport)
	if in.Google != "" {
		to, err := url.Parse(in.Google)
		if err != nil || to.Hostname() != "127.0.0.1" {
			return nil, errors.New("a made-up Google must be on this computer")
		}
		google = madeUpGoogle{to}
	}
	in.gate, err = asof.Open(asof.Options{Archive: in.Archive, Stored: in.Stored, Notes: filepath.Join(state, "inbox.jsonl"), Google: google})
	return in, err
}

// madeUpGoogle gets what is meant for Google, with the real host in the path.
type madeUpGoogle struct{ to *url.URL }

func (m madeUpGoogle) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Path, r.URL.RawPath = "/"+r.URL.Host+r.URL.Path, ""
	r.URL.Scheme, r.URL.Host, r.Host = m.to.Scheme, m.to.Host, m.to.Host
	return http.DefaultTransport.RoundTrip(r)
}

func (s *simulation) google() http.RoundTripper {
	if s.inbox == nil {
		return nil
	}
	return s.inbox.gate
}

func (s *simulation) openInbox(ctx context.Context, service *connectors.Service) error {
	if s.inbox == nil {
		return nil
	}
	return service.OpenInbox(ctx, s.inbox.signIn)
}

// inboxHTTP tells what can be seen of the saved account at this moment, and
// what is not known about it.
func (s *simulation) inboxHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method != http.MethodGet:
		simFailure(w, 405, "use GET")
	case s.inbox == nil:
		simFailure(w, 409, "this Host has no saved account")
	default:
		settingsJSON(w, 200, s.inbox.gate.Summary(clock.Now()))
	}
}
