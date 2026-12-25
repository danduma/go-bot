package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// outcomeMessage reads messages/{messageId}/outcome.
func outcomeMessage(suffix string) (string, bool) {
	rest, found := strings.CutPrefix(suffix, "messages/")
	id, ended := strings.CutSuffix(rest, "/outcome")
	return id, found && ended && id != "" && !strings.Contains(id, "/")
}

// serveMessageOutcome takes what a device saw the owner do with a message. A
// client reports opened only for a message that is on the screen; loading it or
// its notice is not enough. It does not start the chat, and says nothing about
// whether the message is one that Kami keeps track of.
func serveMessageOutcome(w http.ResponseWriter, r *http.Request, options NativeWorkerHTTPOptions, id, messageID string) {
	var input struct {
		Outcome string `json:"outcome"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&input) != nil || input.Outcome != "opened" && input.Outcome != "dismissed" {
		writeSessionJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_outcome"})
		return
	}
	if options.OwnerOutcome != nil {
		if err := options.OwnerOutcome(r.Context(), id, messageID, input.Outcome); err != nil {
			slog.Warn("record message outcome", "error", err)
			writeSessionJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "outcome_failed"})
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// reportReaction counts a saved reaction as an answer. The reaction stands also
// when this fails or the caller has left.
func reportReaction(c *gin.Context, worker NativeWorkerHTTPRuntime, options NativeWorkerHTTPOptions) {
	if options.OwnerOutcome == nil {
		return
	}
	quote, err := worker.QuoteMessage(c.Param("messageId"))
	if err == nil {
		err = options.OwnerOutcome(context.WithoutCancel(c.Request.Context()), c.Param("id"), quote.MessageID, "answered")
	}
	if err != nil {
		slog.Warn("record message outcome", "error", err)
	}
}
