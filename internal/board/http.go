package board

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const Path = "/v1/board"

// Handler serves the pages. Refresh asks the background Agent for a run now.
type Handler struct {
	Store   *Store
	Refresh func() error
	Running func() bool
	Memory  Memory
	Image   func(ctx context.Context, id string) ([]byte, error)
}

// Memory is what the assistant remembers, shown to the user for editing.
type Memory interface {
	Texts() (user, notes string, err error)
	ReplaceText(target, text string) error
}

var ErrDisabled = errors.New("proactive_disabled")

func reply(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	read := func(value any) bool {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		decoder.DisallowUnknownFields()
		if decoder.Decode(value) != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) {
			reply(w, 400, map[string]string{"error": "invalid_request"})
			return false
		}
		return true
	}
	done := func(err error) {
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, ErrNotFound):
			reply(w, 404, map[string]string{"error": "not_found"})
		case errors.Is(err, ErrDisabled):
			reply(w, 409, map[string]string{"error": ErrDisabled.Error()})
		default:
			reply(w, 400, map[string]string{"error": err.Error()})
		}
	}
	kind, id, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, Path), "/"), "/")
	route := r.Method + " " + kind
	if id != "" {
		route += "/id"
	}
	switch route {
	case "GET ":
		state := h.Store.Snapshot()
		state.Notices = nil
		reply(w, 200, struct {
			State
			Running bool `json:"running"`
		}{state, h.Running != nil && h.Running()})
	case "GET notices":
		after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		if err != nil {
			after = 1<<62 - 1 // First contact: learn the position only.
		}
		rows, latest := h.Store.NoticesAfter(after)
		reply(w, 200, map[string]any{"notices": rows, "latest": latest})
	case "GET memory":
		user, notes, err := h.Memory.Texts()
		if err != nil {
			reply(w, 503, map[string]string{"error": "memory_unavailable"})
			return
		}
		reply(w, 200, map[string]string{"user": user, "notes": notes})
	case "PATCH memory":
		var input struct {
			User  *string `json:"user"`
			Notes *string `json:"notes"`
		}
		if !read(&input) {
			return
		}
		var err error
		if input.User != nil {
			err = h.Memory.ReplaceText("user", *input.User)
		}
		if err == nil && input.Notes != nil {
			err = h.Memory.ReplaceText("memory", *input.Notes)
		}
		done(err)
	case "GET media/id":
		if h.Image == nil || !slices.ContainsFunc(h.Store.Snapshot().Media, func(item Media) bool { return item.ID == id }) {
			done(ErrNotFound)
			return
		}
		data, err := h.Image(r.Context(), id)
		if err != nil {
			done(ErrNotFound)
			return
		}
		w.Header().Set("Content-Type", http.DetectContentType(data))
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		_, _ = w.Write(data)
	case "PATCH settings":
		var input Settings
		if read(&input) {
			done(h.Store.Configure(input))
		}
	case "POST refresh":
		done(h.Refresh())
	case "POST goals":
		var input GoalChange
		if !read(&input) {
			return
		}
		goal, err := h.Store.CreateGoal(input)
		if err != nil {
			done(err)
			return
		}
		reply(w, 201, goal)
	case "PATCH goals/id":
		var input GoalChange
		if !read(&input) {
			return
		}
		goal, err := h.Store.UpdateGoal(id, input)
		if err != nil {
			done(err)
			return
		}
		reply(w, 200, goal)
	case "DELETE goals/id":
		done(h.Store.RemoveGoal(id))
	case "DELETE ideas/id":
		done(h.Store.RemoveIdea(id))
	case "PATCH feed/id":
		var input struct {
			Feedback string `json:"feedback"`
		}
		if read(&input) {
			done(h.Store.RatePost(id, input.Feedback))
		}
	case "DELETE feed/id":
		done(h.Store.RemovePost(id))
	default:
		http.NotFound(w, r)
	}
}
