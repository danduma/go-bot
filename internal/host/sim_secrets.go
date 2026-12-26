//go:build sim

package host

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
)

// guard keeps the sign-ins of a run out of what a model gets. The tools cannot
// reach them, so a request that holds one shows a hole. Nothing that the run
// does afterwards could be trusted, so it ends there.
type guard struct {
	known  func() []string
	broken atomic.Bool
}

var errSecret = errors.New("a request to the model held a secret of this simulation; it was neither sent nor recorded, and this Host sends nothing more")

// shortestSecret is enough to tell a real key from a word. The scripted model
// has none.
const shortestSecret = 12

func (s *simulation) secrets() []string {
	out := []string{os.Getenv("HOST_API_TOKEN"), s.model.Key}
	if s.inbox != nil {
		out = append(out, s.inbox.gate.Secrets()...)
	}
	return out
}

// holdsSecret looks for a secret as it is, and as an address or an encoded file
// would hold it. In Base64 a text looks different at each of three offsets.
func holdsSecret(body []byte, secrets []string) bool {
	for _, secret := range secrets {
		if len(secret) < shortestSecret {
			continue
		}
		forms := []string{secret, url.QueryEscape(secret), url.PathEscape(secret)}
		for offset := range 3 {
			whole := []byte(secret[offset:])
			whole = whole[:len(whole)/3*3]
			forms = append(forms, base64.RawStdEncoding.EncodeToString(whole), base64.RawURLEncoding.EncodeToString(whole))
		}
		for _, form := range forms {
			if bytes.Contains(body, []byte(form)) {
				return true
			}
		}
	}
	return false
}

// check refuses what holds a secret, and everything after it.
func (g *guard) check(body []byte) error {
	if g.broken.Load() || holdsSecret(body, g.known()) {
		g.broken.Store(true)
		return errSecret
	}
	return nil
}

type guardedTransport struct {
	guard *guard
	next  http.RoundTripper
}

func (t guardedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.guard.broken.Load() {
		return nil, errSecret
	}
	if r.Body == nil {
		return t.next.RoundTrip(r) // The record refuses it.
	}
	raw, err := io.ReadAll(r.Body)
	if err = errors.Join(err, r.Body.Close()); err != nil {
		return nil, fmt.Errorf("look for secrets: %w", err)
	}
	if err := t.guard.check(raw); err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return t.next.RoundTrip(r)
}
