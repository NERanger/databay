package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/NERanger/databay/internal/blob"
	"github.com/NERanger/databay/internal/inspect"
	"github.com/NERanger/databay/internal/model"
	"github.com/NERanger/databay/internal/store"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSONBody(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

func mapStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, blob.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrInvalid), errors.Is(err, blob.ErrInvalidDigest), errors.Is(err, blob.ErrDigestMismatch):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleHeadBlob(w http.ResponseWriter, r *http.Request) {
	digest := strings.ToLower(r.PathValue("sha256"))
	size, err := s.blobs.Stat(digest)
	if err != nil {
		if errors.Is(err, blob.ErrNotFound) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if errors.Is(err, blob.ErrInvalidDigest) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("ETag", `"`+digest+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Accept-Ranges", "bytes")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleGetBlob(w http.ResponseWriter, r *http.Request) {
	digest := strings.ToLower(r.PathValue("sha256"))
	f, err := s.blobs.Open(digest)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("ETag", `"`+digest+`"`)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, digest, info.ModTime(), f)
}

func (s *Server) commitRecording(ctx context.Context, id string, req model.CommitRequest) (*model.Recording, int, error) {
	if len(req.Files) == 0 {
		return nil, http.StatusBadRequest, errors.New("files must be non-empty")
	}

	inputs := make([]inspect.FileInput, 0, len(req.Files))
	for i := range req.Files {
		req.Files[i].SHA256 = strings.ToLower(strings.TrimSpace(req.Files[i].SHA256))
		if req.Files[i].Filename == "" || strings.ContainsAny(req.Files[i].Filename, `/\`) {
			return nil, http.StatusBadRequest, fmt.Errorf("invalid filename %q", req.Files[i].Filename)
		}
		sz, err := s.blobs.Stat(req.Files[i].SHA256)
		if err != nil {
			if errors.Is(err, blob.ErrNotFound) {
				return nil, http.StatusUnprocessableEntity, fmt.Errorf("missing blob %s for %s", req.Files[i].SHA256, req.Files[i].Filename)
			}
			return nil, statusForStoreError(err), err
		}
		if req.Files[i].SizeBytes <= 0 {
			req.Files[i].SizeBytes = sz
		} else if req.Files[i].SizeBytes != sz {
			return nil, http.StatusBadRequest, fmt.Errorf("size mismatch for %s: declared %d, actual %d", req.Files[i].Filename, req.Files[i].SizeBytes, sz)
		}
		p, err := s.blobs.Path(req.Files[i].SHA256)
		if err != nil {
			return nil, statusForStoreError(err), err
		}
		inputs = append(inputs, inspect.FileInput{
			Role:      req.Files[i].Role,
			Filename:  req.Files[i].Filename,
			BlobPath:  p,
			SizeBytes: sz,
		})
	}

	inspected := s.inspector.InspectBundle(inputs)
	rec, err := s.store.CommitRecording(ctx, id, req, inspected)
	if err != nil {
		return nil, statusForStoreError(err), err
	}
	return rec, http.StatusOK, nil
}

func statusForStoreError(err error) int {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, blob.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, store.ErrInvalid), errors.Is(err, blob.ErrInvalidDigest), errors.Is(err, blob.ErrDigestMismatch):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func (s *Server) handleCommitRecording(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req model.CommitRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid json: %v", err))
		return
	}
	rec, status, err := s.commitRecording(r.Context(), id, req)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleListRecordings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := model.ListFilter{
		Query:           q.Get("query"),
		Source:          q.Get("source"),
		Device:          q.Get("device"),
		Quality:         model.Quality(q.Get("quality")),
		IncludeBroken:   q.Get("include_broken") == "1" || strings.EqualFold(q.Get("include_broken"), "true"),
		HasArtifactKind: q.Get("has_artifact_kind"),
		HasEventKind:    q.Get("has_event_kind"),
		View:            q.Get("view"),
	}
	if tags := q["tag"]; len(tags) > 0 {
		filter.Tags = tags
	}
	if anyTags := q["any_tag"]; len(anyTags) > 0 {
		filter.AnyTags = anyTags
	}
	if v := q.Get("min_duration_s"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid min_duration_s")
			return
		}
		filter.MinDurationSec = &f
	}
	if v := q.Get("max_duration_s"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid max_duration_s")
			return
		}
		filter.MaxDurationSec = &f
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		filter.Limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid offset")
			return
		}
		filter.Offset = n
	}
	for _, raw := range q["metric"] {
		mf, err := parseMetricExpr(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		filter.MetricFilters = append(filter.MetricFilters, mf)
	}

	recs, err := s.store.ListRecordings(r.Context(), filter)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	if recs == nil {
		recs = []model.Recording{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"recordings": recs})
}

func parseMetricExpr(expr string) (model.MetricFilter, error) {
	ops := []string{">=", "<=", "!=", "=", ">", "<"}
	for _, op := range ops {
		idx := strings.Index(expr, op)
		if idx > 0 {
			key := strings.TrimSpace(expr[:idx])
			valStr := strings.TrimSpace(expr[idx+len(op):])
			val, err := strconv.ParseFloat(valStr, 64)
			if err != nil || key == "" {
				return model.MetricFilter{}, fmt.Errorf("invalid metric filter %q", expr)
			}
			return model.MetricFilter{Key: key, Op: op, Value: val}, nil
		}
	}
	return model.MetricFilter{}, fmt.Errorf("invalid metric filter %q (expected key<op>value)", expr)
}

func (s *Server) handleGetRecording(w http.ResponseWriter, r *http.Request) {
	rec, err := s.store.GetRecording(r.Context(), r.PathValue("id"))
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleAnnotateRecording(w http.ResponseWriter, r *http.Request) {
	var req model.AnnotateRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid json: %v", err))
		return
	}
	rec, err := s.store.AnnotateRecording(r.Context(), r.PathValue("id"), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleAddEvent(w http.ResponseWriter, r *http.Request) {
	var req model.AddEventRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid json: %v", err))
		return
	}
	ev, err := s.store.AddEvent(r.Context(), r.PathValue("id"), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ev)
}

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	events, err := s.store.ListEvents(r.Context(), r.PathValue("id"))
	if err != nil {
		mapStoreError(w, err)
		return
	}
	if events == nil {
		events = []model.Event{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) handleRegisterArtifact(w http.ResponseWriter, r *http.Request) {
	var req model.RegisterArtifactRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid json: %v", err))
		return
	}
	req.SHA256 = strings.ToLower(strings.TrimSpace(req.SHA256))
	sz, err := s.blobs.Stat(req.SHA256)
	if err != nil {
		if errors.Is(err, blob.ErrNotFound) {
			writeError(w, http.StatusUnprocessableEntity, fmt.Sprintf("missing blob %s", req.SHA256))
			return
		}
		mapStoreError(w, err)
		return
	}
	if req.SizeBytes <= 0 {
		req.SizeBytes = sz
	} else if req.SizeBytes != sz {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("size mismatch: declared %d, actual %d", req.SizeBytes, sz))
		return
	}
	art, err := s.store.UpsertArtifact(r.Context(), r.PathValue("id"), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, art)
}

func (s *Server) handleListViews(w http.ResponseWriter, r *http.Request) {
	views, err := s.store.ListViews(r.Context())
	if err != nil {
		mapStoreError(w, err)
		return
	}
	if views == nil {
		views = []model.SavedView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"views": views})
}

func (s *Server) handleSaveView(w http.ResponseWriter, r *http.Request) {
	var view model.SavedView
	if err := decodeJSONBody(r, &view); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid json: %v", err))
		return
	}
	view.Name = r.PathValue("name")
	saved, err := s.store.SaveView(r.Context(), view)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.Stats(r.Context())
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}
