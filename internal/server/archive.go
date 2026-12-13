package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/paran01d/agent-stage/internal/archive"
	"github.com/paran01d/agent-stage/internal/drive"
	"github.com/paran01d/agent-stage/internal/store"
)

// Drive uploads one stream into the user's Google Drive.
type Drive interface {
	Status(ctx context.Context) (drive.Status, error)
	Create(ctx context.Context, up drive.Upload) (drive.File, error)
	Update(ctx context.Context, fileID string, up drive.Upload) (drive.File, error)
	List(ctx context.Context, folderID string) ([]drive.File, error)
	Download(ctx context.Context, fileID string) ([]byte, string, error)
	Trash(ctx context.Context, fileID string) error
}

func (s *Server) filesOn() bool {
	return s.Archive != nil && s.Drive != nil
}

func (s *Server) handleFilesStatus(w http.ResponseWriter, r *http.Request) {
	if !s.filesOn() {
		writeError(w, http.StatusNotFound, errors.New("not available"))
		return
	}
	st, err := s.Drive.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	if !s.filesOn() {
		writeError(w, http.StatusNotFound, errors.New("not available"))
		return
	}
	id := r.PathValue("id")
	st, body, ok := s.Store.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("stream not found"))
		return
	}
	link, err := s.Drive.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if !link.Linked {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "google drive is not linked",
			"linked": false,
		})
		return
	}
	up := drive.Upload{
		Name: archive.ObjectName(st.Title, string(st.Kind), st.ContentType, time.Now()),
		MIME: st.ContentType,
		Body: body,
		Props: map[string]string{
			"stage_id":      st.ID,
			"kind":          string(st.Kind),
			"content_type":  st.ContentType,
			"session_title": st.SessionTitle,
			"title":         st.Title,
		},
	}
	var file drive.File
	if prev, exists := s.Archive.Get(id); exists && prev.DriveFileID != "" {
		file, err = s.Drive.Update(r.Context(), prev.DriveFileID, up)
		if errors.Is(err, drive.ErrNotFound) {
			file, err = s.Drive.Create(r.Context(), up)
		}
	} else {
		file, err = s.Drive.Create(r.Context(), up)
	}
	if errors.Is(err, drive.ErrNotLinked) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "google drive is not linked",
			"linked": false,
		})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	rec := recordFrom(st, file, up.Name, len(body))
	if err := s.Archive.Put(rec); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleArchiveList(w http.ResponseWriter, r *http.Request) {
	if !s.filesOn() {
		writeError(w, http.StatusNotFound, errors.New("not available"))
		return
	}
	items, err := s.reconcile(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleArchiveGet(w http.ResponseWriter, r *http.Request) {
	if !s.filesOn() {
		writeError(w, http.StatusNotFound, errors.New("not available"))
		return
	}
	rec, ok := s.Archive.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("saved stream not found"))
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleArchiveContent(w http.ResponseWriter, r *http.Request) {
	if !s.filesOn() {
		writeError(w, http.StatusNotFound, errors.New("not available"))
		return
	}
	rec, ok := s.Archive.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("saved stream not found"))
		return
	}
	body, mime, err := s.Drive.Download(r.Context(), rec.DriveFileID)
	if errors.Is(err, drive.ErrNotFound) {
		_ = s.Archive.Delete(rec.StreamID)
		writeError(w, http.StatusNotFound, errors.New("saved stream not found"))
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	ct := rec.ContentType
	if ct == "" {
		ct = mime
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) handleArchiveDelete(w http.ResponseWriter, r *http.Request) {
	if !s.filesOn() {
		writeError(w, http.StatusNotFound, errors.New("not available"))
		return
	}
	id := r.PathValue("id")
	rec, ok := s.Archive.Get(id)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.Drive.Trash(r.Context(), rec.DriveFileID); err != nil && !errors.Is(err, drive.ErrNotFound) {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if err := s.Archive.Delete(id); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) reconcile(ctx context.Context) ([]archive.Record, error) {
	link, err := s.Drive.Status(ctx)
	if err != nil || !link.Linked || link.FolderID == "" {
		return s.Archive.List(), err
	}
	files, err := s.Drive.List(ctx, link.FolderID)
	if err != nil {
		return s.Archive.List(), nil
	}
	seen := make(map[string]struct{}, len(files))
	for _, f := range files {
		if f.ID == "" {
			continue
		}
		seen[f.ID] = struct{}{}
		sid := f.Props["stage_id"]
		if sid == "" {
			continue
		}
		savedAt := f.Created
		title := f.Props["title"]
		if prev, ok := s.Archive.Get(sid); ok {
			if !prev.SavedAt.IsZero() {
				savedAt = prev.SavedAt
			}
			if title == "" {
				title = prev.Title
			}
		}
		if savedAt.IsZero() {
			savedAt = time.Now().UTC()
		}
		if title == "" {
			title = titleFrom(f)
		}
		rec := archive.Record{
			StreamID:     sid,
			DriveFileID:  f.ID,
			Title:        title,
			Kind:         f.Props["kind"],
			ContentType:  f.Props["content_type"],
			SessionTitle: f.Props["session_title"],
			Bytes:        f.Size,
			SavedAt:      savedAt,
			WebViewLink:  f.WebViewLink,
			Name:         f.Name,
		}
		if err := s.Archive.Put(rec); err != nil {
			return nil, err
		}
	}
	if err := s.Archive.DropMissing(seen); err != nil {
		return nil, err
	}
	return s.Archive.List(), nil
}

func recordFrom(st store.Stream, file drive.File, name string, n int) archive.Record {
	title := st.Title
	if title == "" {
		title = titleFrom(file)
	}
	kind := string(st.Kind)
	if kind == "" {
		kind = file.Props["kind"]
	}
	ct := st.ContentType
	if ct == "" {
		ct = file.MIME
	}
	when := time.Now().UTC()
	return archive.Record{
		StreamID:     st.ID,
		DriveFileID:  file.ID,
		Title:        title,
		Kind:         kind,
		ContentType:  ct,
		SessionTitle: st.SessionTitle,
		Bytes:        n,
		SavedAt:      when,
		WebViewLink:  file.WebViewLink,
		Name:         name,
	}
}

var _ Drive = (*drive.Client)(nil)

func titleFrom(f drive.File) string {
	if f.Name != "" {
		return f.Name
	}
	return f.ID
}
