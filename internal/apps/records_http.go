package apps

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"

	"kami/harness/clock"
	"kami/internal/approvals"
)

func recordInteger(r *http.Request, name string) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, ErrInvalid
	}
	return n, nil
}

func (s *Store) recordRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/apps/{id}/records/collections", func(w http.ResponseWriter, r *http.Request) {
		names, err := s.RecordCollections(r.Context(), r.PathValue("id"))
		respond(w, map[string]any{"collections": names}, err)
	})
	mux.HandleFunc("GET /v1/apps/{id}/records/changes", func(w http.ResponseWriter, r *http.Request) {
		after, err := recordInteger(r, "after")
		limit, limitErr := recordInteger(r, "limit")
		if err != nil || limitErr != nil {
			respond(w, nil, ErrInvalid)
			return
		}
		page, err := s.RecordChanges(r.Context(), r.PathValue("id"), int64(after), limit)
		respond(w, page, err)
	})
	mux.HandleFunc("GET /v1/apps/{id}/records", func(w http.ResponseWriter, r *http.Request) {
		s.listRecordsHTTP(w, r, r.URL.Query().Get("collection"))
	})
	mux.HandleFunc("GET /v1/apps/{id}/records/{collection}", func(w http.ResponseWriter, r *http.Request) {
		s.listRecordsHTTP(w, r, r.PathValue("collection"))
	})
	mux.HandleFunc("GET /v1/apps/{id}/records/{collection}/{record}", func(w http.ResponseWriter, r *http.Request) {
		record, err := s.GetRecord(r.Context(), r.PathValue("id"), r.PathValue("collection"), r.PathValue("record"))
		respond(w, record, err)
	})
	mux.HandleFunc("POST /v1/apps/{id}/records", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Changes []RecordMutation `json:"changes"`
		}
		if err := decodeLimit(w, r, &in, MaxRecordsBytes); err != nil {
			respond(w, nil, err)
			return
		}
		if in.Changes == nil {
			respond(w, nil, ErrInvalid)
			return
		}
		// The Host chooses where the owner sees the request. Page/model input
		// cannot route approval cards into an arbitrary conversation.
		result, err := s.SubmitRecordBatch(r.Context(), r.PathValue("id"), s.pageOrigin(), in.Changes)
		if err == nil && result.Pending {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(result)
			return
		}
		respond(w, result, err)
	})
	mux.HandleFunc("POST /v1/apps/{id}/records/restore", func(w http.ResponseWriter, r *http.Request) {
		build, err := readBuildID(w, r)
		if err != nil {
			respond(w, nil, err)
			return
		}
		id := r.PathValue("id")
		result, err := s.RequestRecordRestore(r.Context(), id, build, approvals.Origin{Chat: ChatOf(id)})
		respondRequest(w, result, err)
	})
	mux.HandleFunc("GET /v1/apps/{id}/export", func(w http.ResponseWriter, r *http.Request) {
		// Finish the archive before writing headers so a failed export is a visible
		// JSON error, rather than a successful but broken ZIP download.
		archive, err := os.CreateTemp("", "kami-app-export-*.zip")
		if err != nil {
			respond(w, nil, err)
			return
		}
		defer os.Remove(archive.Name())
		defer archive.Close()
		if err := s.ExportRecords(r.Context(), r.PathValue("id"), archive); err != nil {
			respond(w, nil, err)
			return
		}
		if _, err := archive.Seek(0, 0); err != nil {
			respond(w, nil, err)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Disposition", `attachment; filename="app.zip"`)
		http.ServeContent(w, r, "app.zip", clock.Now(), archive)
	})
}

func (s *Store) listRecordsHTTP(w http.ResponseWriter, r *http.Request, collection string) {
	opts := RecordListOptions{OrderBy: r.URL.Query().Get("orderBy")}
	var err error
	opts.Limit, err = recordInteger(r, "limit")
	if err == nil {
		opts.Offset, err = recordInteger(r, "offset")
	}
	if raw := r.URL.Query().Get("where"); raw != "" && err == nil {
		if json.Unmarshal([]byte(raw), &opts.Where) != nil || opts.Where == nil {
			err = ErrInvalid
		}
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	records, err := s.ListRecords(r.Context(), r.PathValue("id"), collection, opts)
	respond(w, map[string]any{"records": records}, err)
}
