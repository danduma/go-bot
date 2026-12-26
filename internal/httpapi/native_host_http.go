package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"kami/harness/content"
	"kami/harness/permission"
	"kami/harness/schedule"
	"kami/harness/session"
	"kami/internal/hostruntime"
	"kami/plugin"

	"github.com/google/uuid"
)

// NewNativeHostHTTP exposes one user Host listener. Activation creates or
// resumes a top-level Session inside the Host. Live Agent requests dispatch to
// that runtime; Schedule history reads the Host task table without activating
// a cold Session. Gateway authenticates and routes by user ID.
func NewNativeHostHTTP(host *hostruntime.NativeHost, options NativeWorkerHTTPOptions) http.Handler {
	visible := options.SessionVisible
	if visible == nil {
		visible = func(string) bool { return true }
	}
	const publicPrefix = "/v1/sessions/"
	type cached struct {
		runtime *hostruntime.NativeRuntime
		handler http.Handler
	}
	var mu sync.Mutex
	var mutationLocks sessionLocks
	var historyCache coldHistoryCache
	publicHandlers := make(map[string]cached)
	chatTimingLimit := newChatTimingLimit()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/topics" || strings.HasPrefix(r.URL.Path, "/v1/topics/") {
			serveTopics(w, r, host, options)
			return
		}
		if r.URL.Path == "/v1/attachments" || strings.HasPrefix(r.URL.Path, "/v1/attachments/") {
			inputAttachmentsHTTP(w, r, options)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == plugin.StreamRequestPath {
			requestPluginStream(w, r, host)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/host/stream" {
			streamHostEvents(w, r, host, visible)
			return
		}
		if r.URL.Path == chatTimingsPath {
			logChatTiming(w, r, chatTimingLimit)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/host/files" {
			serveHostFiles(w, r, options.HostFilesRoot)
			return
		}
		if r.URL.Path == hostSchedulePath || strings.HasPrefix(r.URL.Path, hostSchedulePath+"/") {
			if host != nil && host.Schedule != nil {
				manageHostSchedules(w, r, host.Schedule)
			} else if r.Method == http.MethodGet && r.URL.Path == hostSchedulePath {
				serveHostSchedules(w, r, options)
			} else {
				writeScheduleError(w, schedule.ErrUnavailable)
			}
			return
		}
		if r.Method == http.MethodGet && (r.URL.Path == "/internal/host/sessions" || r.URL.Path == "/v1/sessions") {
			if host.List == nil {
				http.Error(w, "Session listing unavailable", http.StatusServiceUnavailable)
				return
			}
			limit, err := sessionListPageParams(r.URL.Query().Get("limit"), r.URL.Query().Get("cursor"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var page sessionformat.SessionListPage
			if r.URL.Path == "/v1/sessions" && r.URL.Query().Get("latest") == "true" && host.LatestSession != nil {
				page, err = host.LatestSession(r.Context())
			} else {
				page, err = host.List(r.Context(), r.URL.Query().Get("cursor"), limit)
			}
			if err != nil {
				http.Error(w, "Session listing failed", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/internal/host/sessions" {
				_ = json.NewEncoder(w).Encode(page)
				return
			}
			listed, err := listedUserPage(page, host.ReadTitle)
			if err != nil {
				http.Error(w, "Session listing failed", http.StatusServiceUnavailable)
				return
			}
			for i := range listed.Sessions {
				listed.Sessions[i].ChatUnread = listedUnread(r.Context(), options, listed.Sessions[i].SessionID)
				listed.Sessions[i].IsMain = host.IsMainSession(listed.Sessions[i].SessionID)
				if app, ok := options.appChat(listed.Sessions[i].SessionID); ok {
					listed.Sessions[i].App = app
				}
				if options.Topics != nil {
					slug, e := options.Topics.ChatTopic(listed.Sessions[i].SessionID)
					if e != nil {
						topicError(w, e)
						return
					}
					listed.Sessions[i].Topic = slug
					_, listed.Sessions[i].TopicChat = primarySessionTopic(options.Topics, listed.Sessions[i].SessionID)
				}
			}
			_ = json.NewEncoder(w).Encode(listed)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/internal/host/image" {
			r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
			var ref content.ImageAttachment
			if err := json.NewDecoder(r.Body).Decode(&ref); err != nil {
				http.Error(w, "invalid image reference", http.StatusBadRequest)
				return
			}
			data, err := options.Images.LoadImage(r.Context(), ref)
			if err != nil {
				http.Error(w, "image attachment unavailable", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", ref.MIMEType)
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(data)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/internal/host/activity" {
			activity, err := host.Activity()
			if err == nil && options.ExtraActivity != nil {
				extra, e := options.ExtraActivity()
				err = e
				if !extra.Idle {
					activity.Idle = false
				}
				if extra.Since.After(activity.Since) {
					activity.Since = extra.Since
				}
			}
			if err != nil {
				http.Error(w, "Host activity unavailable", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(activity)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/internal/host/sessions/main" {
			var input struct {
				SessionID string `json:"sessionId"`
				Locale    string `json:"locale"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&input) != nil || uuid.Validate(input.SessionID) != nil || (input.Locale != "" && input.Locale != "en" && input.Locale != "zh-CN") {
				writeSessionJSON(w, 400, map[string]string{"error": "invalid_main_session"})
				return
			}
			if err := host.EnsureMainSession(r.Context(), input.SessionID, input.Locale); err != nil {
				writeSessionJSON(w, 503, map[string]string{"error": "main_session_unavailable"})
				return
			}
			writeSessionJSON(w, 200, map[string]string{"sessionId": input.SessionID})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/internal/host/sessions" {
			r.Body = http.MaxBytesReader(w, r.Body, 1024)
			var request struct {
				SessionID          string `json:"sessionId"`
				WorkspaceSessionID string `json:"workspaceSessionId,omitempty"`
				Topic              string `json:"topic"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || uuid.Validate(request.SessionID) != nil {
				http.Error(w, "invalid Session ID", http.StatusBadRequest)
				return
			}
			if !topicDestination(w, options, request.Topic) {
				return
			}
			if _, ok := host.Session(request.SessionID); !ok {
				// The same requested ID can be retried after an uncertain create.
				// Resume first so an already persisted journal is never replaced.
				_, err := host.Activate(r.Context(), request.SessionID, true)
				if errors.Is(err, os.ErrNotExist) {
					if request.WorkspaceSessionID == "" {
						_, err = host.Activate(r.Context(), request.SessionID, false)
					} else if uuid.Validate(request.WorkspaceSessionID) == nil && host.ReadSessionHeader != nil {
						header, readErr := host.ReadSessionHeader(r.Context(), request.WorkspaceSessionID)
						if readErr != nil {
							http.Error(w, "Workspace Session unavailable", http.StatusNotFound)
							return
						}
						_, err = host.ActivateInWorkspace(r.Context(), request.SessionID, schedule.TargetCreate{CWD: header.CWD})
					} else {
						http.Error(w, "invalid Workspace Session ID", http.StatusBadRequest)
						return
					}
				}
				if errors.Is(err, hostruntime.ErrHostSessionActive) {
					_, err = host.AwaitSession(r.Context(), request.SessionID)
				}
				if err != nil {
					http.Error(w, "Session creation failed", http.StatusServiceUnavailable)
					return
				}
			}
			if request.Topic != "" {
				if err := options.Topics.MoveChat(r.Context(), request.SessionID, request.Topic); err != nil {
					topicError(w, err)
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"sessionId": request.SessionID, "topic": request.Topic})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/internal/host/sessions/") {
			rest := strings.TrimPrefix(r.URL.Path, "/internal/host/sessions/")
			id, action, found := strings.Cut(rest, "/")
			if found && uuid.Validate(id) == nil {
				switch {
				case r.Method == http.MethodGet && action == "exists":
					if err := host.CheckScheduleTarget(r.Context(), id); errors.Is(err, hostruntime.ErrHostSessionArchived) {
						http.NotFound(w, r)
						return
					} else if err != nil {
						http.Error(w, "Session unavailable", http.StatusServiceUnavailable)
						return
					}
					if host.SessionLogInfo != nil {
						_, err := host.SessionLogInfo(id)
						if errors.Is(err, os.ErrNotExist) {
							http.NotFound(w, r)
							return
						}
						if err != nil {
							http.Error(w, "Session unavailable", http.StatusServiceUnavailable)
							return
						}
					} else if _, ok := host.Session(id); !ok {
						http.NotFound(w, r)
						return
					}
					w.WriteHeader(http.StatusNoContent)
					return
				case r.Method == http.MethodGet && action == "activity":
					runtime, ok := host.Session(id)
					if !ok {
						http.NotFound(w, r)
						return
					}
					activity, err := runtime.Activity()
					if err != nil {
						http.Error(w, "Session activity unavailable", http.StatusServiceUnavailable)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(activity)
					return
				case r.Method == http.MethodPost && action == "stop":
					err := host.StopSession(r.Context(), id)
					switch {
					case errors.Is(err, hostruntime.ErrHostSessionAbsent):
						http.NotFound(w, r)
					case err != nil:
						http.Error(w, "Session stop failed", http.StatusServiceUnavailable)
					default:
						w.WriteHeader(http.StatusNoContent)
					}
					return
				}
			}
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1/sessions" {
			var input struct {
				Topic string `json:"topic"`
			}
			if r.Body != nil {
				err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input)
				if err != nil && !errors.Is(err, io.EOF) {
					writeSessionJSON(w, 400, map[string]string{"error": "invalid_session_request"})
					return
				}
			}
			if !topicDestination(w, options, input.Topic) {
				return
			}
			id := uuid.NewString()
			if _, err := host.Activate(r.Context(), id, false); err != nil {
				http.Error(w, "Session creation failed", http.StatusServiceUnavailable)
				return
			}
			if input.Topic != "" {
				if err := options.Topics.MoveChat(r.Context(), id, input.Topic); err != nil {
					topicError(w, err)
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"sessionId": id, "topic": input.Topic})
			return
		}
		if !strings.HasPrefix(r.URL.Path, publicPrefix) {
			http.NotFound(w, r)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, publicPrefix)
		id, suffix, _ := strings.Cut(rest, "/")
		if r.Method == http.MethodPatch && suffix == "" && rest == id && uuid.Validate(id) == nil {
			unlock, ok := mutationLocks.lock(r.Context(), id)
			if !ok {
				return
			}
			defer unlock()
			moveSessionTopic(w, r, host, options, id)
			return
		}
		if !visible(id) {
			http.NotFound(w, r)
			return
		}
		if host.Archived != nil && (len(id) != 36 || uuid.Validate(id) != nil) {
			http.NotFound(w, r)
			return
		}
		if messageID, ok := outcomeMessage(suffix); ok && r.Method == http.MethodPut {
			serveMessageOutcome(w, r, options, id, messageID)
			return
		}
		if r.Method == http.MethodPut && suffix == "read" && uuid.Validate(id) == nil {
			serveMarkRead(w, r, host, options, id)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && id != "" {
			if r.Method == http.MethodPost && suffix == "messages" {
				done, err := receiveUpload(w, r)
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					writeSessionJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "input_too_large"})
					return
				}
				if err != nil {
					writeSessionJSON(w, http.StatusBadRequest, map[string]string{"error": "input_upload_failed"})
					return
				}
				defer done()
			}
			_, live := host.Session(id)
			if !live || !runtimeOrders(r.Method, suffix) {
				unlock, ok := mutationLocks.lock(r.Context(), id)
				if !ok {
					return
				}
				defer unlock()
			}
		}
		if r.Method == http.MethodDelete && suffix == "" && rest == id && uuid.Validate(id) == nil {
			// A topic keeps its main chat. Archiving the topic hides both.
			if _, fixed := primarySessionTopic(options.Topics, id); fixed {
				writeSessionJSON(w, http.StatusConflict, map[string]string{"error": "topic_chat_fixed"})
				return
			}
			if _, fixed := options.appChat(id); fixed {
				writeSessionJSON(w, http.StatusConflict, map[string]string{"error": "app_chat_fixed"})
				return
			}
			err := host.ArchiveSessionWithActivity(r.Context(), id, r.URL.Query().Get("stopActivity") == "true")
			switch {
			case err == nil:
				historyCache.invalidate(id)
				mu.Lock()
				delete(publicHandlers, id)
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
			case errors.Is(err, os.ErrNotExist):
				http.NotFound(w, r)
			case errors.Is(err, hostruntime.ErrMainSessionArchive):
				writeSessionJSON(w, http.StatusConflict, map[string]string{"error": "main_session_cannot_archive"})
			case errors.Is(err, hostruntime.ErrHostSessionBusy):
				writeSessionJSON(w, http.StatusConflict, map[string]string{"error": "session_busy"})
			case errors.Is(err, schedule.ErrSessionHasSchedule):
				writeSessionJSON(w, http.StatusConflict, map[string]string{"error": "session_has_schedule"})
			default:
				writeSessionJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "session_archive_failed"})
			}
			return
		}
		if err := host.CheckScheduleTarget(r.Context(), id); err != nil {
			if errors.Is(err, hostruntime.ErrHostSessionArchived) {
				http.NotFound(w, r)
			} else {
				http.Error(w, "Session unavailable", http.StatusServiceUnavailable)
			}
			return
		}

		if attachmentID, ok := strings.CutPrefix(suffix, "attachments/"); ok && r.Method == http.MethodGet {
			downloadSessionAttachment(w, r, host, options, id, attachmentID)
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(suffix, "schedules/") {
			parts := strings.Split(suffix, "/")
			if len(parts) != 3 || parts[0] != "schedules" || parts[1] == "" || parts[2] != "history" || uuid.Validate(id) != nil {
				http.NotFound(w, r)
				return
			}
			if host.Schedule == nil {
				http.Error(w, "Schedule unavailable", http.StatusServiceUnavailable)
				return
			}
			limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
			if err != nil || limit < 1 || limit > 100 {
				http.Error(w, "invalid Schedule history limit", http.StatusBadRequest)
				return
			}
			var before *string
			if values, present := r.URL.Query()["before"]; present {
				value := ""
				if len(values) > 0 {
					value = values[0]
				}
				before = &value
			}
			page, err := host.Schedule.HistoryFor(id, parts[1], limit, before)
			if err != nil {
				http.Error(w, "Schedule history unavailable", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if page.Code != "" {
				_ = json.NewEncoder(w).Encode(map[string]string{"id": page.ID, "code": page.Code})
			} else {
				_ = json.NewEncoder(w).Encode(page)
			}
			return
		}
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && suffix == "files/content" {
			if host.WorkspaceForSession == nil || uuid.Validate(id) != nil {
				http.NotFound(w, r)
				return
			}
			workspace := host.WorkspaceForSession(id)
			if workspace == "" {
				http.NotFound(w, r)
				return
			}
			serveWorkspaceFile(w, r, workspace)
			return
		}
		if r.Method == http.MethodGet && suffix == "stream" && r.URL.Query().Get("view") == "chat" && uuid.Validate(id) == nil {
			defer host.AttachChatStream(id)()
		}
		runtime, ok := host.Session(id)

		if r.Method == http.MethodGet && suffix == "transcript" && (ok || host.ReadHistory != nil) {
			serveWindowTranscript(w, r, host, id, runtime)
			return
		}
		if r.Method == http.MethodGet && !ok && host.ReadHistory != nil && (suffix == "permissions" || suffix == "questions") {
			value, err := host.SessionHistoryWindow(r.Context(), id, sessionformat.HistoryRequest{Kind: sessionformat.HistoryState})
			if errors.Is(err, os.ErrNotExist) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				writeSessionJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "transcript_unavailable"})
				return
			}
			if suffix == "permissions" {
				writeSessionJSON(w, http.StatusOK, historyPermission(value))
			} else {
				questions, err := historyQuestions(value, true)
				if err != nil {
					writeSessionJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "agent_questions_unavailable"})
					return
				}
				writeSessionJSON(w, http.StatusOK, map[string]any{"questions": questions})
			}
			return
		}

		if r.Method == http.MethodGet && !ok && host.ReadHistory != nil && suffix == "stream" && r.URL.Query().Get("view") == "chat" {
			runtime, r = waitForIndexedChatRuntime(w, r, host, id)
			if runtime == nil {
				return
			}
			ok = true
		}
		coldChatRead := suffix == "questions" || suffix == "permissions" ||
			(suffix == "stream" && r.URL.Query().Get("view") == "chat")
		if r.Method == http.MethodGet && (suffix == "recall" || suffix == "transcript" || !ok && coldChatRead) {
			var events []sessionformat.Event
			var err error
			if ok {
				events, err = runtime.DurableSessionEvents()
			} else if host.ReadSession != nil && uuid.Validate(id) == nil {
				var artifact sessionformat.PhysicalArtifact
				artifact, err = historyCache.load(r.Context(), host, id)
				events = artifact.Events
			} else {
				err = os.ErrNotExist
			}
			if errors.Is(err, os.ErrNotExist) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				writeSessionJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "transcript_unavailable"})
				return
			}
			switch suffix {
			case "recall":
				writeSessionJSON(w, http.StatusOK, sessionRecallRecords(events, r.URL.Query().Get("turn")))
				return
			case "transcript":
				serveChatTranscript(w, r, host, id, events, runtime)
				return
			case "permissions":
				writeSessionJSON(w, http.StatusOK, permission.Read(events))
				return
			case "questions":
				writeSessionJSON(w, http.StatusOK, map[string]any{"questions": coldChatQuestions(events)})
				return
			case "stream":
				runtime, r = waitForChatRuntime(w, r, host, id, events)
				if runtime == nil {
					return
				}
				ok = true
			}
		}
		if r.Method == http.MethodPut && suffix == "title" && uuid.Validate(id) == nil {
			if _, fixed := primarySessionTopic(options.Topics, id); fixed {
				writeSessionJSON(w, 409, map[string]string{"error": "topic_chat_title_fixed"})
				return
			}
			if _, fixed := options.appChat(id); fixed {
				writeSessionJSON(w, 409, map[string]string{"error": "app_chat_title_fixed"})
				return
			}
			if host.IsMainSession(id) {
				writeSessionJSON(w, 409, map[string]string{"error": "main_session_title_fixed"})
				return
			}
			var input struct {
				Title string `json:"title"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil || sessionformat.NormalizeTitle(input.Title, 80) == "" {
				writeSessionJSON(w, 400, map[string]string{"error": "invalid_session_title"})
				return
			}
			if !ok {
				var err error
				runtime, err = host.Activate(r.Context(), id, true)
				if errors.Is(err, hostruntime.ErrHostSessionActive) {
					runtime, err = host.AwaitSession(r.Context(), id)
				}
				if errors.Is(err, os.ErrNotExist) || errors.Is(err, hostruntime.ErrHostSessionArchived) {
					http.NotFound(w, r)
					return
				}
				if err != nil {
					writeSessionJSON(w, 503, map[string]string{"error": "session_title_unavailable"})
					return
				}
			}
			title, err := runtime.RenameTitle(r.Context(), input.Title)
			if err != nil {
				writeSessionJSON(w, 503, map[string]string{"error": "session_title_unavailable"})
				return
			}
			historyCache.invalidate(id)
			writeSessionJSON(w, 200, map[string]string{"title": title})
			return
		}
		if !ok && r.Method == http.MethodGet && suffix == "events" && uuid.Validate(id) == nil {
			serveColdSessionHistory(w, r, host, &historyCache, id)
			return
		}
		reaction := r.Method == http.MethodPut && strings.HasPrefix(suffix, "messages/") && strings.HasSuffix(suffix, "/reaction")
		if !ok && uuid.Validate(id) == nil && (reaction || r.Method == http.MethodPost &&
			(suffix == "messages" || suffix == "permissions" || (strings.HasPrefix(suffix, "questions/") && strings.HasSuffix(suffix, "/answer")))) {
			historyCache.invalidate(id)
			var err error
			runtime, err = host.Activate(r.Context(), id, true)
			if errors.Is(err, hostruntime.ErrHostSessionActive) {
				runtime, err = host.AwaitSession(r.Context(), id)
			}
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, hostruntime.ErrHostSessionArchived) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				http.Error(w, "Session recovery failed", http.StatusServiceUnavailable)
				return
			}
			ok = true
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		entry, found := publicHandlers[id]
		if !found || entry.runtime != runtime {
			sessionOptions := options

			entry = cached{runtime: runtime, handler: NewNativeWorkerHTTP(runtime, runtime.Identity, sessionOptions)}
			publicHandlers[id] = entry
		}
		mu.Unlock()
		entry.handler.ServeHTTP(w, r)
	})
}
