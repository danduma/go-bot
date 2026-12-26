package connectors

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"kami/thirdparty/accounts"
)

type ChatCheck struct {
	Step   string            `json:"step"`
	Values map[string]string `json:"values"`
}

// desktopJSON is the file Google offers for a Desktop client. It holds the client
// ID and secret, so nobody has to copy them out.
var desktopJSON = accounts.Field{ID: "desktopJSON", Label: "Downloaded Desktop client JSON", Secret: true}

func (s *Service) chatSetup(p chatPending, f *ChatFlow) error {
	service, _ := accounts.Find(f.Service)
	f.Step, f.Fields = "credentials", service.Fields
	if service.OAuth != nil {
		f.Redirect = service.RedirectURI()
	}
	if f.Service != "google" {
		return nil
	}
	project := ""
	f.Step = "project"
	err := s.store.db.QueryRow(`SELECT step,project FROM connector_chat_setup WHERE session=? AND call=?`, p.session, p.call).Scan(&f.Step, &project)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	switch f.Step {
	case "project":
		existing := desktopJSON
		existing.Optional = true
		f.Fields = []accounts.Field{existing, {ID: "projectId", Label: "Google Cloud project ID"}, {ID: "cloudAccessToken", Label: "Temporary Cloud access token", Secret: true}}
	case "personal":
		f.Fields = []accounts.Field{{ID: "confirmation", Label: "I configured Personal mode for this project with its creator account"}}
	case "credentials":
		f.Fields = []accounts.Field{desktopJSON}
	}
	return nil
}

// CheckChat resolves the owner-scoped saved card before inspecting any values.
// Only project metadata is persisted; OAuth still authenticates the credentials.
func (s *Service) CheckChat(ctx context.Context, session, call string, in ChatCheck) (flow ChatFlow, err error) {
	if _, err := s.chatRequest(ctx, session, call); err != nil {
		return ChatFlow{}, err
	}
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	p, err := s.pendingChat(session, call)
	if err != nil {
		return ChatFlow{}, err
	}
	defer func() {
		if p.Status == "setup" && errors.Is(err, ErrInvalid) {
			p.Error = strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")
			_ = s.saveChat(p)
		}
	}()
	if p.Status != "setup" {
		// A successful credential submission may have lost its HTTP response.
		if (in.Step == "credentials" || in.Values[desktopJSON.ID] != "") && p.ConnectionID != "" {
			return s.chatView(p)
		}
		return ChatFlow{}, invalid("refresh the current setup step")
	}
	f, err := s.chatView(p)
	if err != nil {
		return ChatFlow{}, err
	}
	if in.Step != f.Step {
		return ChatFlow{}, invalid("refresh the current setup step")
	}
	next, project := "", ""
	if p.Service == "google" {
		switch in.Step {
		case "project":
			// Someone who already has a client needs no guided setup, as in
			// Settings. Google checks the client itself during sign-in.
			if strings.TrimSpace(in.Values[desktopJSON.ID]) != "" {
				in.Values, err = googleDesktopValues("", in.Values)
				break
			}
			project, err = s.checkGoogleProject(ctx, in.Values, p.parts)
			next = "personal"
		case "personal":
			if in.Values["confirmation"] != "true" {
				err = invalid("confirm Personal mode in Google Auth Platform using the account that created the app; this is your confirmation, not API verification")
			}
			next = "credentials"
		case "credentials":
			err = s.store.db.QueryRow(`SELECT project FROM connector_chat_setup WHERE session=? AND call=?`, session, call).Scan(&project)
			if err == nil {
				in.Values, err = googleDesktopValues(project, in.Values)
			}
		}
	}
	if err != nil {
		return ChatFlow{}, err
	}
	if next != "" {
		_, err = s.store.db.Exec(`INSERT INTO connector_chat_setup(session,call,step,project) VALUES(?,?,?,?) ON CONFLICT(session,call) DO UPDATE SET step=excluded.step,project=CASE WHEN excluded.project='' THEN connector_chat_setup.project ELSE excluded.project END`, session, call, next, project)
		if err != nil {
			return ChatFlow{}, err
		}
		p.Error = ""
		if err = s.saveChat(p); err != nil {
			return ChatFlow{}, err
		}
	} else {
		// Reuse ordinary connection selection after a retry/crash, preserving any
		// access the owner already chose. Add itself always defaults to read-only.
		if err = s.advanceChat(&p); err != nil {
			return ChatFlow{}, err
		}
		if p.ConnectionID == "" {
			add := Input{Service: p.Service, Method: App, Values: in.Values}
			if len(p.parts) > 0 {
				// The sign-in asks for reading only, unless the card asks for changes.
				// Kami then needs the owner's approval for what cannot be undone.
				ask, changes := Ask, []string{}
				if p.Changes {
					changes = p.parts
				}
				add.Parts, add.Access, add.changes = &p.parts, &ask, &changes
			}
			c, addErr := s.Add(ctx, add)
			if addErr != nil {
				return ChatFlow{}, addErr
			}
			p.ConnectionID, p.Status, p.Error = c.ID, "signin", ""
			if err = s.saveChat(p); err != nil {
				return ChatFlow{}, err
			}
		}
	}
	return s.chatView(p)
}

// The project needs only the APIs of what the owner ticked.
var googleSetupAPIs = map[string][]string{
	"mail": {"gmail.googleapis.com"}, "calendar": {"calendar-json.googleapis.com"},
	"files": {"drive.googleapis.com", "docs.googleapis.com", "sheets.googleapis.com", "slides.googleapis.com"},
}

func (s *Service) checkGoogleProject(ctx context.Context, values map[string]string, parts []string) (string, error) {
	project, token := strings.TrimSpace(values["projectId"]), strings.TrimSpace(values["cloudAccessToken"])
	if project == "" || token == "" {
		return "", invalid("enter the project ID and a temporary Cloud access token from Google Cloud Shell (gcloud auth print-access-token)")
	}
	var detail struct {
		Name  string `json:"name"`
		ID    string `json:"projectId"`
		State string `json:"state"`
	}
	if err := s.googleSetupGET(ctx, "https://cloudresourcemanager.googleapis.com/v3/projects/"+url.PathEscape(project), token, &detail); err != nil {
		return "", err
	}
	if detail.State != "ACTIVE" || detail.ID == "" || !strings.HasPrefix(detail.Name, "projects/") {
		return "", invalid("Google did not return an active project")
	}
	apis := []string{}
	for _, part := range []string{"mail", "calendar", "files"} {
		if len(parts) == 0 || slices.Contains(parts, part) {
			apis = append(apis, googleSetupAPIs[part]...)
		}
	}
	for _, api := range apis {
		var service struct {
			State string `json:"state"`
		}
		if err := s.googleSetupGET(ctx, "https://serviceusage.googleapis.com/v1/"+detail.Name+"/services/"+api, token, &service); err != nil {
			return "", err
		}
		if service.State != "ENABLED" {
			return "", invalid("enable " + api + " in the selected Google project")
		}
	}
	return detail.ID, nil
}

func (s *Service) googleSetupGET(ctx context.Context, address, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := http.Client{Transport: s.options.Transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return invalid("could not reach Google to check setup; retry with a current Cloud access token")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return invalid(fmt.Sprintf("Google setup check returned HTTP %d; check the project, Cloud token and Resource Manager/Service Usage permissions", res.StatusCode))
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out); err != nil {
		return invalid("Google returned an unreadable setup response")
	}
	return nil
}

// googleDesktopValues reads the client ID and secret from the downloaded file. A
// project is given only when the guided setup has checked one.
func googleDesktopValues(project string, values map[string]string) (map[string]string, error) {
	var document struct {
		Installed *struct {
			Project string `json:"project_id"`
			ID      string `json:"client_id"`
			Secret  string `json:"client_secret"`
		} `json:"installed"`
	}
	if json.Unmarshal([]byte(values[desktopJSON.ID]), &document) != nil || document.Installed == nil {
		return nil, invalid("paste the downloaded Desktop app client JSON (installed), not a Web client")
	}
	c := document.Installed
	id, secret := strings.TrimSpace(c.ID), strings.TrimSpace(c.Secret)
	if id == "" || secret == "" {
		return nil, invalid("the Desktop JSON has no client ID or client secret; download it again from Google")
	}
	if project != "" && c.Project != project {
		return nil, invalid("the Desktop JSON must belong to the checked project")
	}
	// This validates the exported configuration, not its current validity at
	// Google. Only the existing authorization-code exchange establishes that.
	return map[string]string{"clientId": id, "clientSecret": secret}, nil
}
