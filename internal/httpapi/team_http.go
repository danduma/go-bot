package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"go-bot/enginebridge"
	"go-bot/internal/inputattachments"
	"go-bot/internal/team/definitions"
	"go-bot/internal/team/domain"
	teamservice "go-bot/internal/team/service"
	teamfiles "go-bot/internal/team/store/files"
)

type teamRunView struct {
	ID              string              `json:"id"`
	BotID           string              `json:"botId"`
	ConversationID  string              `json:"conversationId"`
	Status          string              `json:"status"`
	Error           string              `json:"error,omitempty"`
	Failure         *enginebridge.Error `json:"failure,omitempty"`
	FailureStage    string              `json:"failureStage,omitempty"`
	Triggers        []string            `json:"triggers"`
	SupersededBy    string              `json:"supersededBy,omitempty"`
	CreatedAt       time.Time           `json:"createdAt"`
	CancelRequested bool                `json:"cancelRequested"`
}
type teamBindingView struct {
	ID             string          `json:"id"`
	BotID          string          `json:"botId"`
	ConversationID string          `json:"conversationId"`
	Epoch          domain.Sequence `json:"epoch"`
	ResetAllowed   bool            `json:"resetAllowed"`
}
type teamConversationView struct {
	domain.Conversation
	Name string `json:"name"`
}

type teamView struct {
	Team          domain.Team            `json:"team"`
	TxSeq         domain.Sequence        `json:"txSeq"`
	Bots          []domain.Bot           `json:"bots"`
	Conversations []teamConversationView `json:"conversations"`
	Runs          []teamRunView          `json:"runs"`
	Bindings      []teamBindingView      `json:"bindings"`
	Questions     []domain.Question      `json:"questions"`
	Flow          []teamFlowView         `json:"flow"`
}

func publicTeam(st domain.State, seq domain.Sequence) teamView {
	v := teamView{Team: st.Team, TxSeq: seq, Bots: []domain.Bot{}, Conversations: []teamConversationView{}, Runs: []teamRunView{}, Bindings: []teamBindingView{}}
	v.Questions = []domain.Question{}
	v.Flow = publicTeamFlow(st)
	for _, q := range st.Questions {
		if q.Recipient == "user" {
			v.Questions = append(v.Questions, q)
		}
	}
	sort.Slice(v.Questions, func(i, j int) bool { return v.Questions[i].CreatedAt.Before(v.Questions[j].CreatedAt) })
	for _, b := range st.Bots {
		v.Bots = append(v.Bots, b)
	}
	sort.Slice(v.Bots, func(i, j int) bool { return v.Bots[i].Name < v.Bots[j].Name })
	for _, c := range st.Conversations {
		name := st.Team.Name
		if c.Kind == "direct" {
			name = st.Bots[c.BotID].Name
		}
		v.Conversations = append(v.Conversations, teamConversationView{Conversation: c, Name: name})
	}
	sort.Slice(v.Conversations, func(i, j int) bool {
		if v.Conversations[i].Kind != v.Conversations[j].Kind {
			return v.Conversations[i].Kind == "group"
		}
		return v.Conversations[i].Name < v.Conversations[j].Name
	})
	runs := make([]domain.Run, 0, len(st.Runs))
	for _, r := range st.Runs {
		runs = append(runs, r)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].Order < runs[j].Order })
	for _, r := range runs {
		v.Runs = append(v.Runs, teamRunView{ID: r.ID, BotID: r.BotID, ConversationID: r.ConversationID, Status: r.Status, Error: r.Error, Failure: r.Failure, FailureStage: r.FailureStage, Triggers: r.Triggers, SupersededBy: r.SupersededBy, CreatedAt: r.CreatedAt, CancelRequested: r.CancelRequested})
	}
	for _, b := range st.Bindings {
		allowed := true
		for _, r := range st.Runs {
			if r.BotID == b.BotID && r.ConversationID == b.ConversationID && r.BlocksContextReset() {
				allowed = false
				break
			}
		}
		v.Bindings = append(v.Bindings, teamBindingView{b.ID, b.BotID, b.ConversationID, b.Epoch, allowed})
	}
	return v
}
func teamJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if status != http.StatusNoContent {
		_ = json.NewEncoder(w).Encode(value)
	}
}
func teamFailure(w http.ResponseWriter, err error) {
	code := enginebridge.Code(err)
	status := 500
	switch {
	case errors.Is(err, teamfiles.ErrNotFound) || code == "not_found":
		status = 404
		code = "not_found"
	case code == "invalid_input" || code == "unsupported":
		status = 400
	case code == "input_too_large":
		status = 413
		code = "input_too_large"
	case code == "definition_in_use" || code == "team_deleting":
		status = 409
	case code == "busy" || code == "result_not_ready" || code == "already_answered":
		status = 409
	case code == "configuration_required" || code == "model_unavailable" || code == "authentication_required" || code == "quota_exceeded":
		status = 409
	case code == "permission_denied":
		status = 403
	case code == "rate_limited":
		status = 429
	case code == "timeout":
		status = 504
	case code == "engine_unavailable" || code == "session_unavailable":
		status = 503
	}
	message := "Team operation failed."
	var e *enginebridge.Error
	if errors.As(err, &e) {
		message = e.Message
	}
	teamJSON(w, status, map[string]any{"error": code, "message": message, "failure": enginebridge.Failure(err, code, message)})
}
func teamDecode(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		teamFailure(w, enginebridge.NewError("invalid_input", "invalid request body"))
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		teamFailure(w, enginebridge.NewError("invalid_input", "request must contain one JSON value"))
		return false
	}
	return true
}

type TeamHTTPOptions struct {
	Definitions *definitions.Library
	Attachments *inputattachments.Store
}

type teamMessageInput struct {
	Content []domain.Block `json:"content"`
	Targets []string       `json:"targets"`
}

// NewTeamHTTP exposes the upper product only. Engine calls stay in Go.
func NewTeamHTTP(service *teamservice.Service, settings ...TeamHTTPOptions) http.Handler {
	mux := http.NewServeMux()
	var options TeamHTTPOptions
	if len(settings) > 0 {
		options = settings[0]
	}
	if options.Definitions != nil {
		registerDefinitionHTTP(mux, options.Definitions)
	}
	mux.HandleFunc("DELETE /v1/teams/{team}", func(w http.ResponseWriter, r *http.Request) {
		if err := service.Delete(r.Context(), r.PathValue("team"), r.URL.Query().Get("deleteWorkspace") == "true"); err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 204, nil)
	})
	mux.HandleFunc("POST /v1/teams/{team}/conversations", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			BotID string `json:"botId"`
		}
		if !teamDecode(w, r, &in) {
			return
		}
		c, err := service.CreateDirect(r.PathValue("team"), in.BotID)
		if err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 201, c)
	})
	mux.HandleFunc("POST /v1/teams/{team}/questions/{question}/answer", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Text string `json:"text"`
		}
		if !teamDecode(w, r, &in) {
			return
		}
		if err := service.AnswerQuestion(r.PathValue("team"), r.PathValue("question"), in.Text); err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 204, nil)
	})
	mux.HandleFunc("POST /v1/teams/{team}/questions/{question}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if err := service.CancelQuestion(r.PathValue("team"), r.PathValue("question")); err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 204, nil)
	})
	mux.HandleFunc("POST /v1/teams/{team}/conversations/{conversation}/stop", func(w http.ResponseWriter, r *http.Request) {
		if err := service.StopGroup(r.PathValue("team"), r.PathValue("conversation")); err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 202, nil)
	})
	mux.HandleFunc("GET /v1/teams", func(w http.ResponseWriter, r *http.Request) {
		teams, err := service.List()
		if err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 200, map[string]any{"teams": teams})
	})
	mux.HandleFunc("GET /v1/teams/engines", func(w http.ResponseWriter, r *http.Request) {
		teamJSON(w, 200, map[string]any{"engines": service.Engines()})
	})
	mux.HandleFunc("POST /v1/teams", func(w http.ResponseWriter, r *http.Request) {
		var in teamservice.CreateInput
		if !teamDecode(w, r, &in) {
			return
		}
		st, err := service.Create(in)
		if err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 201, publicTeam(st, 1))
	})
	mux.HandleFunc("GET /v1/teams/{team}", func(w http.ResponseWriter, r *http.Request) {
		st, seq, err := service.Read(r.PathValue("team"))
		if err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 200, publicTeam(st, seq))
	})
	mux.HandleFunc("PATCH /v1/teams/{team}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name         string  `json:"name"`
			Archived     *bool   `json:"archived"`
			Instructions *string `json:"instructions"`
		}
		if !teamDecode(w, r, &in) {
			return
		}
		values := []string{}
		if in.Instructions != nil {
			values = append(values, *in.Instructions)
		}
		if err := service.UpdateTeam(r.PathValue("team"), in.Name, in.Archived, values...); err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 204, nil)
	})
	mux.HandleFunc("POST /v1/teams/{team}/bots", func(w http.ResponseWriter, r *http.Request) {
		var in teamservice.BotInput
		if !teamDecode(w, r, &in) {
			return
		}
		b, err := service.AddBot(r.PathValue("team"), in)
		if err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 201, b)
	})
	mux.HandleFunc("PUT /v1/teams/{team}/bots/{bot}", func(w http.ResponseWriter, r *http.Request) {
		var in teamservice.BotInput
		if !teamDecode(w, r, &in) {
			return
		}
		if err := service.UpdateBot(r.PathValue("team"), r.PathValue("bot"), in); err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 204, nil)
	})
	mux.HandleFunc("GET /v1/teams/{team}/conversations/{conversation}/messages", func(w http.ResponseWriter, r *http.Request) {
		st, _, err := service.Read(r.PathValue("team"))
		if err != nil {
			teamFailure(w, err)
			return
		}
		cid := r.PathValue("conversation")
		if _, ok := st.Conversations[cid]; !ok {
			teamFailure(w, teamfiles.ErrNotFound)
			return
		}
		all := st.Messages[cid]
		end := len(all)
		if before := r.URL.Query().Get("before"); before != "" {
			n, err := strconv.ParseUint(before, 10, 64)
			if err != nil || n == 0 || n > uint64(len(all))+1 {
				teamFailure(w, enginebridge.NewError("invalid_input", "invalid message cursor"))
				return
			}
			end = int(n) - 1
		}
		start := max(0, end-100)
		page := append([]domain.Message{}, all[start:end]...)
		for i := range page {
			page[i].Origin = nil
		}
		before := ""
		if start > 0 {
			before = strconv.Itoa(start + 1)
		}
		teamJSON(w, 200, map[string]any{"messages": page, "before": before})
	})
	mux.HandleFunc("POST /v1/teams/{team}/conversations/{conversation}/messages", func(w http.ResponseWriter, r *http.Request) {
		var in teamMessageInput
		if !decodeTeamMessage(w, r, options.Attachments, &in) {
			return
		}
		m, runs, err := service.Post(r.PathValue("team"), r.PathValue("conversation"), in.Content, in.Targets)
		if err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 201, map[string]any{"message": m, "runs": runs})
	})
	mux.HandleFunc("POST /v1/teams/{team}/runs/{run}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if err := service.Cancel(r.PathValue("team"), r.PathValue("run")); err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 202, map[string]string{"state": "cancel_requested"})
	})
	mux.HandleFunc("POST /v1/teams/{team}/runs/{run}/retry", func(w http.ResponseWriter, r *http.Request) {
		id, err := service.Retry(r.PathValue("team"), r.PathValue("run"))
		if err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 201, map[string]string{"runId": id})
	})
	mux.HandleFunc("POST /v1/teams/{team}/conversations/{conversation}/bots/{bot}/reset", func(w http.ResponseWriter, r *http.Request) {
		if err := service.Reset(r.PathValue("team"), r.PathValue("conversation"), r.PathValue("bot")); err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 204, nil)
	})
	mux.HandleFunc("GET /v1/teams/{team}/runs/{run}/interactions", func(w http.ResponseWriter, r *http.Request) {
		pending, err := service.Interactions(r.Context(), r.PathValue("team"), r.PathValue("run"))
		if err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 200, map[string]any{"interactions": pending})
	})
	mux.HandleFunc("POST /v1/teams/{team}/runs/{run}/interactions", func(w http.ResponseWriter, r *http.Request) {
		var in enginebridge.InteractionAnswer
		if !teamDecode(w, r, &in) {
			return
		}
		if err := service.Answer(r.Context(), r.PathValue("team"), r.PathValue("run"), in); err != nil {
			teamFailure(w, err)
			return
		}
		teamJSON(w, 204, nil)
	})

	return mux
}

// Multipart admission shares ordinary chat's ordered staging and size limits.
// Only this HTTP boundary knows how native input attachments are persisted.
func decodeTeamMessage(w http.ResponseWriter, r *http.Request, store *inputattachments.Store, in *teamMessageInput) bool {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "multipart/form-data" {
		return teamDecode(w, r, in)
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCreatorInputRequestBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		teamFailure(w, enginebridge.NewError("invalid_input", "invalid message upload"))
		return false
	}
	metadata, parts, err := stageNativeMessageParts(r.Context(), reader)
	defer func() {
		for _, part := range parts {
			_ = part.file.Close()
		}
	}()
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.Is(err, errInputTooLarge) || errors.As(err, &tooLarge) {
			teamFailure(w, enginebridge.NewError("input_too_large", "message upload exceeds limits"))
		} else {
			teamFailure(w, enginebridge.NewError("invalid_input", "invalid message upload"))
		}
		return false
	}
	decoder := json.NewDecoder(strings.NewReader(metadata))
	decoder.DisallowUnknownFields()
	if decoder.Decode(in) != nil || decoder.Decode(new(any)) != io.EOF {
		teamFailure(w, enginebridge.NewError("invalid_input", "invalid message content"))
		return false
	}
	if len(parts) > 0 && store == nil {
		teamFailure(w, enginebridge.NewError("engine_unavailable", "attachment storage unavailable"))
		return false
	}
	// Reject unsupported image parts before publishing any attachment.
	for _, part := range parts {
		if part.kind == "image" && part.mediaType != "image/png" && part.mediaType != "image/jpeg" && part.mediaType != "image/webp" && part.mediaType != "image/gif" {
			teamFailure(w, enginebridge.NewError("invalid_input", "unsupported image attachment"))
			return false
		}
	}
	blocks := make([]domain.Block, 0, len(parts)+len(in.Content))
	for _, part := range parts {
		if _, err := part.file.Seek(0, io.SeekStart); err != nil {
			teamFailure(w, enginebridge.NewError("storage_error", "attachment could not be read"))
			return false
		}
		mediaType := part.mediaType
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		ref, err := store.Save(r.Context(), enginebridge.ResourceUpload{Name: part.name, MediaType: mediaType, Reader: part.file})
		if err != nil {
			teamFailure(w, err)
			return false
		}
		blocks = append(blocks, domain.Block{Type: part.kind, Resource: &ref})
	}
	in.Content = append(blocks, in.Content...)
	return true
}
