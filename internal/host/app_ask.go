package host

import (
	"context"
	"net/http"

	"kami/harness/agent"
	"kami/internal/accountsettings"
	"kami/internal/apps"
)

// newAppAsk builds the service behind kami.ask, for pages and jobs. It asks the model
// that is chosen for the main chat, which is the one that people know as Kami.
func newAppAsk(store *apps.Store, account *accountsettings.Store, models *hostModels) *apps.AskService {
	return apps.NewAskService(store, apps.AskOptions{
		Market: func(ctx context.Context, id string) (bool, error) { return marketApp(ctx, store, account, id) },
		Model: func(context.Context) (agent.TurnModel, error) {
			return models.backgroundRoute(account.Snapshot().MainSessionID)
		},
	})
}

// withAppAsk adds the routes of kami.ask to the other routes of apps.
func withAppAsk(ask *apps.AskService, others http.Handler) http.Handler {
	routes := ask.Handler()
	mux := http.NewServeMux()
	mux.Handle("POST /v1/apps/{id}/ask", routes)
	mux.Handle("GET /v1/apps/{id}/ask-usage", routes)
	mux.Handle("/", others)
	return mux
}
