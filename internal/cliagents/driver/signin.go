package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// SignInPrompt is what a person needs to sign in on a page of the vendor.
type SignInPrompt struct {
	URL       string
	UserCode  string // to type on that page
	NeedsCode bool   // the page shows a code, or leads to an address, that has to come back
}

type SignInRequest struct {
	Show  func(SignInPrompt)
	Codes <-chan string // what a person brings back from the page

	// Only for OpenCode, which signs in to many services. Without a method it takes the
	// key, or else the service's first way to sign in on a page.
	Service, Method, APIKey string
	Answer                  map[string]any // to the questions of some methods
}

// Login says whose account a CLI works with.
type Login struct {
	SignedIn bool
	Name     string // an email address, for the owner to recognize it
	Plan     string
	// Keys has a key for each service that the CLI is signed in to: the name of the service
	// for OpenCode, and "" for the others, which have one login. A key is the same for the
	// same login and different for others. It is empty if the CLI does not say enough to tell.
	Keys map[string]string
}

// SignInExpired means that the vendor waits no longer.
const SignInExpired = "sign_in_expired"

// SignIn signs a CLI in, in the folder of its account, and returns when the CLI says that
// it is done. While it runs, and if it fails, an earlier login stays in place. That was
// checked with a login in the folder and a sign-in that was cancelled or got a wrong code,
// for codex 0.180.0, Claude Code 2.1.357, agy 1.6.4 and OpenCode 2.6.7.
func SignIn(ctx context.Context, cli string, env Environment, r SignInRequest) error {
	switch cli {
	case "codex":
		return codexSignIn(ctx, env, r)
	case "claude":
		// It would open the link on the Host as well.
		env.Variables = append(slices.Clone(env.Variables), "BROWSER=/bin/false")
		return pageSignIn(ctx, env, r, "auth", "login", "--claudeai")
	case "agy":
		return pageSignIn(ctx, env, r, "login", "--no-browser")
	case "opencode":
		return openCodeSignIn(ctx, env, r)
	}
	return fmt.Errorf("unknown agent %s", cli)
}

// codexSignIn uses a code that the person types on the page, because the other way leads
// back to an address on the Host.
func codexSignIn(ctx context.Context, env Environment, r SignInRequest) error {
	return catalogueLines(ctx, env, []string{"app-server"}, func(c *catalogue) error {
		if err := c.greetCodex(); err != nil {
			return err
		}
		var prompt struct{ LoginID, VerificationURL, UserCode string }
		if err := c.call("account/login/start", object{"type": "chatgptDeviceCode"}, &prompt); err != nil {
			return err
		}
		if prompt.VerificationURL == "" || prompt.UserCode == "" {
			return fail(ProtocolError, "Codex gave no link to sign in", nil)
		}
		// The end can come at once, but only after the answer.
		r.Show(SignInPrompt{URL: prompt.VerificationURL, UserCode: prompt.UserCode})
		for {
			line, err := c.read()
			if err != nil {
				return err
			}
			var ended struct {
				Method string
				Params struct {
					LoginID string
					Success bool
					Error   string
				}
			}
			if json.Unmarshal(line, &ended) != nil || ended.Method != "account/login/completed" || ended.Params.LoginID != prompt.LoginID {
				continue
			}
			if !ended.Params.Success {
				return fail(SignInNeeded, firstOf(ended.Params.Error, "Codex did not sign in"), nil)
			}
			return nil
		}
	})
}

// pageSignIn is for a command that prints a link, takes one line, and ends.
func pageSignIn(ctx context.Context, env Environment, r SignInRequest, arguments ...string) error {
	p, err := Start(env, env.Files, arguments...)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = p.Stop(nil) })
	ended := make(chan struct{})
	defer func() { stop(); close(ended); _ = p.Stop(nil) }()
	go func() {
		select {
		case code := <-r.Codes:
			_ = p.WriteLine(ctx, []byte(code)) // If it has ended, it says why.
		case <-ended:
		}
	}()
	for shown := false; ; {
		line, err := p.ReadLine()
		if at := strings.Index(string(line), "https://"); at >= 0 && !shown {
			shown = true
			r.Show(SignInPrompt{URL: strings.Fields(string(line[at:]))[0], NeedsCode: true})
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if left := p.Stop(nil); left != nil {
		return left
	}
	if exit := p.Exit(); exit.Code != 0 {
		return fail(SignInNeeded, lastComplaint(exit), exit)
	}
	return nil
}

// lastComplaint leaves out what a CLI logs before it says what is wrong.
func lastComplaint(exit Exit) string {
	lines := strings.Split(exit.Stderr, "\n")
	return firstOf(strings.TrimPrefix(strings.TrimSpace(lines[len(lines)-1]), "Error: "), exit.Error())
}

func openCodeSignIn(ctx context.Context, env Environment, r SignInRequest) error {
	return withOpenCode(ctx, env, func(ctx context.Context, server *openCode) error {
		path := "/api/integration/" + url.PathEscape(r.Service) + "/connect/"
		if r.APIKey != "" {
			if _, err := server.service(ctx, r.Service, takesKeys); err != nil {
				return err
			}
			return server.do(ctx, http.MethodPost, path+"key", object{"key": r.APIKey}, nil)
		}
		service, err := server.service(ctx, r.Service, func(s openCodeService) bool { _, found := s.offers("oauth", r.Method); return found })
		if err != nil {
			return err
		}
		method, found := service.offers("oauth", r.Method)
		if !found {
			return fail(SignInNeeded, service.Name+" has no page to sign in on and needs an API key", nil)
		}
		body := object{"methodID": method}
		if r.Answer != nil {
			body["answer"] = r.Answer
		}
		var begun struct {
			Data struct {
				AttemptID, URL, Instructions, Mode string
				Paste                              bool
			}
		}
		if err := server.do(ctx, http.MethodPost, path+"oauth", body, &begun); err != nil {
			return err
		}
		if begun.Data.AttemptID == "" || begun.Data.URL == "" {
			return fail(ProtocolError, "OpenCode gave no link to sign in", nil)
		}
		prompt := SignInPrompt{URL: begun.Data.URL, NeedsCode: begun.Data.Mode == "code" || begun.Data.Paste}
		if code, found := strings.CutPrefix(begun.Data.Instructions, "Enter code: "); found {
			prompt.UserCode = strings.TrimSpace(code)
		}
		r.Show(prompt)
		path += "oauth/" + url.PathEscape(begun.Data.AttemptID)
		for {
			select {
			case code := <-r.Codes:
				if err := server.do(ctx, http.MethodPost, path+"/complete", object{"code": code}, nil); err != nil {
					return err
				}
			case <-time.After(500 * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
			var now struct {
				Data struct{ Status, Message string }
			}
			if err := server.do(ctx, http.MethodGet, path, nil, &now); err != nil {
				return err
			}
			switch now.Data.Status {
			case "complete":
				return nil
			case "expired":
				return fail(SignInExpired, "the link has expired", nil)
			case "failed":
				return fail(SignInNeeded, firstOf(now.Data.Message, "OpenCode did not sign in"), nil)
			}
		}
	})
}

// WhoAmI reads whose login is in the account's folder.
func WhoAmI(ctx context.Context, cli string, env Environment) (login Login, err error) {
	switch cli {
	case "codex":
		return codexLogin(ctx, env)
	case "claude":
		var status struct {
			LoggedIn                       bool
			Email, OrgID, SubscriptionType string
		}
		output, err := answerOf(ctx, env, "auth", "status")
		if json.Unmarshal(output, &status) != nil {
			return login, errors.Join(fail(ProtocolError, "Claude Code did not say who is signed in", nil), err)
		}
		// It ends with an error when nobody is signed in.
		return Login{SignedIn: status.LoggedIn, Name: status.Email, Plan: status.SubscriptionType, Keys: oneLogin(status.Email, status.OrgID)}, nil
	case "agy":
		if _, err := answerOf(ctx, env, "login", "--status"); err != nil {
			if strings.Contains(err.Error(), "not signed in") {
				return login, nil
			}
			return login, err
		}
		login.SignedIn = true
		// The status does not say more than that, and the use of the account does.
		if usage, err := readAgyUsage(ctx, env); err == nil {
			login.Name, login.Plan, login.Keys = usage.Email, usage.Plan, oneLogin(usage.Email, usage.ProjectID)
		}
		return login, nil
	case "opencode":
		err = withOpenCode(ctx, env, func(ctx context.Context, server *openCode) error {
			credentials, err := server.credentials(ctx)
			if err != nil {
				return err
			}
			login.Keys = map[string]string{}
			for _, credential := range credentials {
				if !credential.Active {
					continue
				}
				login.SignedIn, login.Name, login.Keys[credential.IntegrationID] = true, credential.Label, ""
				service, err := server.service(ctx, credential.IntegrationID, func(s openCodeService) bool { return len(s.Connections) > 0 })
				if err != nil {
					continue // The login is there, only not whose it is.
				}
				for _, connection := range service.Connections {
					if connection.ID == credential.ID && connection.Experimental.Identity != "" {
						login.Keys[credential.IntegrationID] = loginKey(credential.IntegrationID, connection.Experimental.Identity)
					}
				}
			}
			return nil
		})
		return login, err
	}
	return login, fmt.Errorf("unknown agent %s", cli)
}

func codexLogin(ctx context.Context, env Environment) (login Login, err error) {
	var answer struct {
		UserID  string
		Account *struct{ Type, Email, PlanType, WorkspaceName string }
	}
	err = catalogueLines(ctx, env, []string{"app-server"}, func(c *catalogue) error {
		if err := c.greetCodex(); err != nil {
			return err
		}
		return c.call("account/read", object{}, &answer)
	})
	if err != nil {
		if strings.Contains(err.Error(), "sign in again") {
			return login, nil // The login is there and of no use any more.
		}
		return login, err
	}
	if account := answer.Account; account != nil {
		// One person can have a plan of their own and others at work, each with its own limits.
		login = Login{SignedIn: true, Name: account.Email, Plan: account.PlanType, Keys: oneLogin(firstOf(answer.UserID, account.Email), account.WorkspaceName)}
	}
	return login, nil
}

func oneLogin(who, where string) map[string]string {
	return map[string]string{"": loginKey(who, where)}
}

// loginKey is empty if the first part is, which is the one that names a person.
func loginKey(who, where string) string {
	if who == "" {
		return ""
	}
	return strings.ToLower(who) + "\x00" + where
}

// SignOut removes the login from the account's folder. The conversations stay.
func SignOut(ctx context.Context, cli string, env Environment) error {
	var err error
	switch cli {
	case "codex":
		return catalogueLines(ctx, env, []string{"app-server"}, func(c *catalogue) error {
			if err := c.greetCodex(); err != nil {
				return err
			}
			return c.call("account/logout", nil, &json.RawMessage{})
		})
	case "claude":
		_, err = answerOf(ctx, env, "auth", "logout")
	case "agy":
		_, err = answerOf(ctx, env, "logout")
	case "opencode":
		return withOpenCode(ctx, env, func(ctx context.Context, server *openCode) error {
			credentials, err := server.credentials(ctx)
			if err != nil {
				return err
			}
			return server.forget(ctx, credentials)
		})
	default:
		err = fmt.Errorf("unknown agent %s", cli)
	}
	return err
}

// answerOf runs a command to its end and returns what it printed, also if it failed.
func answerOf(ctx context.Context, env Environment, arguments ...string) ([]byte, error) {
	p, err := Start(env, env.Files, arguments...)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = p.Stop(nil) })
	defer stop()
	_ = p.CloseInput()
	var output []byte
	for {
		line, readErr := p.ReadLine()
		output = append(append(output, line...), '\n')
		if readErr != nil {
			break
		}
	}
	left := p.Stop(nil)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if exit := p.Exit(); exit.Code != 0 {
		return output, fail(ExecutionFailed, lastComplaint(exit), exit)
	}
	return output, left
}
