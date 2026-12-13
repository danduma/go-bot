package httpapi

import (
	"go-bot/enginebridge"
	"go-bot/internal/team/definitions"
	"net/http"
)

func registerDefinitionHTTP(mux *http.ServeMux, l *definitions.Library) {
	mux.HandleFunc("GET /v1/teams/definitions", func(w http.ResponseWriter, r *http.Request) {
		v, err := l.Catalog()
		if err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 200, v)
	})
	for _, method := range []string{"POST", "PUT"} {
		suffix := ""
		if method == "PUT" {
			suffix = "/{definition}"
		}
		mux.HandleFunc(method+" /v1/teams/definitions/bots"+suffix, func(w http.ResponseWriter, r *http.Request) {
			var b definitions.Bot
			if !teamDecode(w, r, &b) {
				return
			}
			if r.Method == "PUT" {
				if b.ID != "" && b.ID != r.PathValue("definition") {
					teamFailure(w, enginebridge.NewError("invalid_input", "definition ID does not match route"))
					return
				}
				b.ID = r.PathValue("definition")
			} else if b.ID != "" {
				teamFailure(w, enginebridge.NewError("invalid_input", "new definitions must not supply an ID"))
				return
			}
			v, err := l.SaveBot(b)
			if err != nil {
				teamFailure(w, err)
				return
			}
			teamJSON(w, 200, v)
		})
		mux.HandleFunc(method+" /v1/teams/definitions/teams"+suffix, func(w http.ResponseWriter, r *http.Request) {
			var change definitions.TeamChange
			if !teamDecode(w, r, &change) {
				return
			}
			if r.Method == "PUT" {
				if change.Team.ID != "" && change.Team.ID != r.PathValue("definition") {
					teamFailure(w, enginebridge.NewError("invalid_input", "definition ID does not match route"))
					return
				}
				change.Team.ID = r.PathValue("definition")
			} else if change.Team.ID != "" {
				teamFailure(w, enginebridge.NewError("invalid_input", "new definitions must not supply an ID"))
				return
			}
			v, err := l.SaveTeam(change)
			if err != nil {
				teamFailure(w, err)
				return
			}
			teamJSON(w, 200, v)
		})
	}
	mux.HandleFunc("DELETE /v1/teams/definitions/{kind}/{definition}", func(w http.ResponseWriter, r *http.Request) {
		if err := l.Delete(r.PathValue("kind"), r.PathValue("definition")); err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 204, nil)
	})
}
