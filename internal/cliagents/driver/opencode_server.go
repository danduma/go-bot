package driver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// openCodeLoads is how long OpenCode may take for its list of services. A new server
// begins to load it only when somebody asks, and says until then that there are none.
var openCodeLoads = 10 * time.Second

// withOpenCode runs a server for as long as work takes, without a conversation.
func withOpenCode(ctx context.Context, env Environment, work func(context.Context, *openCode) error) error {
	server := &openCode{password: env.Variable("OPENCODE_SERVER_PASSWORD")}
	return converse(ctx, env, "", func(line []byte) (bool, error) {
		_, rest, found := strings.Cut(string(line), "http://")
		server.address = "http://" + strings.TrimSpace(rest)
		return found, nil
	}, func(ctx context.Context) error {
		err := work(ctx, server)
		if errors.As(err, new(*openCodeAnswer)) && !errors.As(err, new(failed)) {
			return openCodeRefusal(err)
		}
		return err
	}, openCodeServe...)
}

// untilLoaded repeats a question until there is something in the answer. After a while it
// lets the empty answer stand.
func untilLoaded(ctx context.Context, ask func() (found bool, err error)) error {
	for end := time.Now().Add(openCodeLoads); ; {
		found, err := ask()
		if err != nil || found || time.Now().After(end) {
			return err
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// openCodeService is one of the services that OpenCode can sign in to.
type openCodeService struct {
	ID, Name string
	Methods  []struct{ ID, Type string }

	Connections []struct {
		ID           string
		Experimental struct{ Identity string }
	}
}

// offers tells whether there is a way to sign in of this type, and with this id if one is
// given.
func (s openCodeService) offers(kind, id string) (string, bool) {
	for _, method := range s.Methods {
		if method.Type == kind && (id == "" || method.ID == id) {
			return method.ID, true
		}
	}
	return "", false
}

// service waits until there is what the caller needs of it: a service with a login is
// there at once, and its ways to sign in follow.
func (o *openCode) service(ctx context.Context, id string, ready func(openCodeService) bool) (openCodeService, error) {
	var found openCodeService
	err := untilLoaded(ctx, func() (bool, error) {
		var list struct{ Data []openCodeService }
		if err := o.do(ctx, http.MethodGet, "/api/integration", nil, &list); err != nil {
			return false, err
		}
		for _, service := range list.Data {
			if service.ID == id {
				found = service
			}
		}
		return found.ID != "" && ready(found), nil
	})
	if err == nil && found.ID == "" {
		err = fail(ExecutionFailed, fmt.Sprintf("OpenCode does not know the service %q", id), nil)
	}
	return found, err
}

func takesKeys(s openCodeService) bool { _, found := s.offers("key", ""); return found }

// openCodeCredential leaves out the secret, which the answer has too.
type openCodeCredential struct {
	ID, IntegrationID, Label string
	Active                   bool
}

func (o *openCode) credentials(ctx context.Context) ([]openCodeCredential, error) {
	var list struct{ Data []openCodeCredential }
	err := o.do(ctx, http.MethodGet, "/api/credential", nil, &list)
	return list.Data, err
}

func (o *openCode) forget(ctx context.Context, credentials []openCodeCredential) error {
	var err error
	for _, credential := range credentials {
		err = errors.Join(err, o.do(ctx, http.MethodDelete, "/api/credential/"+url.PathEscape(credential.ID), nil, nil))
	}
	return err
}

// OpenCodeKey is an API key for a service that OpenCode knows.
type OpenCodeKey struct{ Service, Key string }

// SetOpenCodeKeys makes these the only logins of an account. After an error it has those
// that it had.
func SetOpenCodeKeys(ctx context.Context, env Environment, keys []OpenCodeKey) error {
	return withOpenCode(ctx, env, func(ctx context.Context, server *openCode) error {
		before, err := server.credentials(ctx)
		if err != nil {
			return err
		}
		for _, key := range keys {
			if _, err = server.service(ctx, key.Service, takesKeys); err == nil {
				err = server.do(ctx, http.MethodPost, "/api/integration/"+url.PathEscape(key.Service)+"/connect/key", object{"key": key.Key}, nil)
			}
			if err != nil {
				return errors.Join(err, server.backTo(ctx, before))
			}
		}
		return server.forget(ctx, before)
	})
}

// backTo removes the logins that were added and uses the earlier ones again.
func (o *openCode) backTo(ctx context.Context, before []openCodeCredential) error {
	now, err := o.credentials(ctx)
	if err != nil {
		return err
	}
	err = o.forget(ctx, slices.DeleteFunc(now, func(c openCodeCredential) bool { return among(before, c.ID) }))
	for _, credential := range before {
		if credential.Active {
			err = errors.Join(err, o.do(ctx, http.MethodPost, "/api/credential/"+url.PathEscape(credential.ID)+"/activate", nil, nil))
		}
	}
	return err
}

func among(credentials []openCodeCredential, id string) bool {
	return slices.ContainsFunc(credentials, func(c openCodeCredential) bool { return c.ID == id })
}
