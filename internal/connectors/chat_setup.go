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
	"strings"
	"time"

	"kami/thirdparty/accounts"
)

type ChatCheck struct {
	Step   string            `json:"step"`
	Values map[string]string `json:"values"`
}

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
		f.Fields = []accounts.Field{{ID: "projectId", Label: "Google Cloud project ID"}, {ID: "cloudAccessToken", Label: "Temporary Cloud access token", Secret: true}}
	case "personal":
		f.Fields = []accounts.Field{{ID: "confirmation", Label: "I configured Personal mode for this project with its creator account"}}
	case "credentials":
		f.Fields = append(append([]accounts.Field{}, service.Fields...), accounts.Field{ID: "desktopJSON", Label: "Downloaded Desktop client JSON", Secret: true})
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
		if in.Step == "credentials" && p.ConnectionID != "" {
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
			project, err = s.checkGoogleProject(ctx, in.Values)
			next = "personal"
		case "personal":
			if in.Values["confirmation"] != "true" {
				err = invalid("confirm Personal mode in Google Auth Platform using the account that created the app; this is your confirmation, not API verification")
			}
			next = "credentials"
		case "credentials":
			err = s.store.db.QueryRow(`SELECT project FROM connector_chat_setup WHERE session=? AND call=?`, session, call).Scan(&project)
			if err == nil {
				var values map[string]string
				values, err = googleDesktopValues(project, in.Values)
				if err == nil {
					in.Values = values
				}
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
			c, addErr := s.Add(ctx, Input{Service: p.Service, Method: App, Values: in.Values})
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

var googleSetupAPIs = []string{"gmail.googleapis.com", "calendar-json.googleapis.com", "drive.googleapis.com", "docs.googleapis.com", "sheets.googleapis.com", "slides.googleapis.com"}

func (s *Service) checkGoogleProject(ctx context.Context, values map[string]string) (string, error) {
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
	for _, api := range googleSetupAPIs {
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

func googleDesktopValues(project string, values map[string]string) (map[string]string, error) {
	var document struct {
		Installed *struct {
			Project string `json:"project_id"`
			ID      string `json:"client_id"`
			Secret  string `json:"client_secret"`
		} `json:"installed"`
	}
	if json.Unmarshal([]byte(values["desktopJSON"]), &document) != nil || document.Installed == nil {
		return nil, invalid("paste the downloaded Desktop app client JSON (installed), not a Web client")
	}
	c := document.Installed
	id, secret := strings.TrimSpace(values["clientId"]), strings.TrimSpace(values["clientSecret"])
	if c.Project != project || c.ID == "" || c.Secret == "" || c.ID != id || c.Secret != secret {
		return nil, invalid("the Desktop JSON must match the checked project, client ID and client secret")
	}
	// This validates the exported configuration, not its current validity at
	// Google. Only the existing authorization-code exchange establishes that.
	return map[string]string{"clientId": id, "clientSecret": secret}, nil
}
