package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go-bot/internal/team/definitions"
)

func TestDefinitionHTTPDoesNotCreateTeamsAndCopiesRemainIndependent(t *testing.T) {
	_, service := teamAPI(t)
	library, err := definitions.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := NewTeamHTTP(service, TeamHTTPOptions{Definitions: library})
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(method, path, strings.NewReader(body)))
		return r
	}
	response := call("GET", "/v1/teams/definitions", "")
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	response = call("POST", "/v1/teams/definitions/bots", `{"name":"Lin","title":"Backend","identity":"Original identity"}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var bot definitions.Bot
	json.Unmarshal(response.Body.Bytes(), &bot)
	if teams, _ := service.List(); len(teams) != 0 {
		t.Fatal("definition created running Team")
	}
	response = call("POST", "/v1/teams", `{"name":"Instance","instructions":"Goal","bots":[{"name":"Lin","title":"Backend","identity":"Original identity","engineRef":"fake","originDefinitionId":"`+bot.ID+`"}]}`)
	if response.Code != 201 {
		t.Fatal(response.Code, response.Body.String())
	}
	var v teamView
	json.Unmarshal(response.Body.Bytes(), &v)
	response = call("PUT", "/v1/teams/definitions/bots/"+bot.ID, `{"name":"Renamed definition","title":"Senior backend","identity":"New identity"}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	response = call(http.MethodGet, "/v1/teams/"+v.Team.ID, "")
	var after teamView
	json.Unmarshal(response.Body.Bytes(), &after)
	if after.Bots[0].Name != "Lin" || after.Bots[0].Identity != "Original identity" || after.Bots[0].Title != "Backend" {
		t.Fatal("definition edit changed instance", after.Bots)
	}
	response = call("DELETE", "/v1/teams/definitions/bots/"+bot.ID, "")
	if response.Code != 204 {
		t.Fatal(response.Code, response.Body.String())
	}
	if _, _, err = service.Read(v.Team.ID); err != nil {
		t.Fatal("definition deletion removed instance", err)
	}
	response = call("PUT", "/v1/teams/definitions/bots/builtin:backend-engineer", `{"name":"No","title":"No","identity":"No"}`)
	if response.Code != 403 {
		t.Fatal("builtins writable", response.Code)
	}
}
