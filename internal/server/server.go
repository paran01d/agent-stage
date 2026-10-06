package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/paran01d/agent-stage/internal/store"
)

const maxBody = 8 << 20

type Server struct {
	Store  *store.Store
	Web    fs.FS
	Logger *log.Logger
	Shares Sharer
	http   *http.Server
}

// Sharer publishes one stream and returns the link a person opens.
// A second call for the same id returns the link already handed out.
type Sharer interface {
	Share(ctx context.Context, id, every, topic, ntfyServer, viewer string) (url string, live bool, err error)
	Current(id string) (url string, live bool, ok bool)
	Stop(id string)
}

func New(st *store.Store, web fs.FS) *Server {
	if st == nil {
		st = store.New()
	}
	s := &Server{
		Store:  st,
		Web:    web,
		Logger: log.New(os.Stderr, "agent-stage: ", log.LstdFlags),
	}
	s.http = &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	return s
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	mux.HandleFunc("GET /api/v1/streams", s.handleList)
	mux.HandleFunc("POST /api/v1/streams", s.handleCreate)
	mux.HandleFunc("GET /api/v1/streams/{id}", s.handleGet)
	mux.HandleFunc("PATCH /api/v1/streams/{id}", s.handlePatch)
	mux.HandleFunc("DELETE /api/v1/streams/{id}", s.handleDelete)
	mux.HandleFunc("POST /api/v1/streams/{id}/append", s.handleAppend)
	mux.HandleFunc("PUT /api/v1/streams/{id}/content", s.handlePutContent)
	mux.HandleFunc("GET /api/v1/streams/{id}/content", s.handleGetContent)
	mux.HandleFunc("GET /api/v1/streams/{id}/share", s.handleShareGet)
	mux.HandleFunc("POST /api/v1/streams/{id}/share", s.handleShareStart)
	mux.HandleFunc("GET /api/v1/events", s.handleEvents)
	mux.HandleFunc("POST /api/v1/focus", s.handleFocus)
	mux.HandleFunc("POST /api/v1/session", s.handleSession)
	if s.Web != nil {
		fileServer := http.FileServer(http.FS(s.Web))
		mux.Handle("GET /assets/", noStore(fileServer))
		mux.HandleFunc("GET /{$}", s.handleIndex)
		mux.HandleFunc("GET /index.html", s.handleIndex)
		mux.HandleFunc("GET /share", s.handleShare)
	}
	return withAccess(mux)
}

func (s *Server) Serve(l net.Listener) error {
	s.http.Addr = l.Addr().String()
	return s.http.Serve(l)
}

func (s *Server) Close() error {
	return s.http.Close()
}

func (s *Server) Handler() http.Handler {
	return s.http.Handler
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	s.serveHTML(w, r, "index.html")
}

func (s *Server) handleShare(w http.ResponseWriter, r *http.Request) {
	s.serveHTML(w, r, "share.html")
}

func (s *Server) serveHTML(w http.ResponseWriter, r *http.Request, name string) {
	b, err := fs.ReadFile(s.Web, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"pid":  os.Getpid(),
		"time": time.Now().UTC(),
	})
}

func (s *Server) handleFocus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StreamID  string `json:"stream_id"`
		SessionID string `json:"session_id"`
	}
	if r.Body != nil {
		defer r.Body.Close()
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
	}
	n := s.Store.Focus(req.StreamID, req.SessionID)
	writeJSON(w, http.StatusOK, map[string]any{"viewers": n})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"session_id"`
		Title     string `json:"title"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.Title) == "" {
		writeError(w, http.StatusBadRequest, errors.New("session_id and title are required"))
		return
	}
	n := s.Store.SetSessionTitle(req.SessionID, req.Title)
	writeJSON(w, http.StatusOK, map[string]any{"updated": n})
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"streams": s.Store.List()})
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req store.CreateRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	st, err := s.Store.Create(req)
	if err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusCreated, st)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	st, _, ok := s.Store.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("stream not found"))
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePatch(w http.ResponseWriter, r *http.Request) {
	var req store.PatchRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	st, err := s.Store.Patch(r.PathValue("id"), req)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.Store.Delete(id) {
		writeError(w, http.StatusNotFound, errors.New("stream not found"))
		return
	}
	if s.Shares != nil {
		s.Shares.Stop(id)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleShareGet(w http.ResponseWriter, r *http.Request) {
	if s.Shares == nil {
		writeError(w, http.StatusNotFound, errors.New("not shared"))
		return
	}
	url, live, ok := s.Shares.Current(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("not shared"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": url, "live": live})
}

func (s *Server) handleShareStart(w http.ResponseWriter, r *http.Request) {
	if s.Shares == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("sharing is not available"))
		return
	}
	var req struct {
		Every  string `json:"every"`
		Topic  string `json:"topic"`
		Server string `json:"server"`
		Viewer string `json:"viewer"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	url, live, err := s.Shares.Share(r.Context(), r.PathValue("id"), req.Every, req.Topic, req.Server, req.Viewer)
	if err != nil {
		status := http.StatusBadGateway
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(err.Error(), "every") || strings.Contains(err.Error(), "topic") {
			status = http.StatusBadRequest
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": url, "live": live})
}

func (s *Server) handleAppend(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(body) > maxBody {
		writeError(w, http.StatusRequestEntityTooLarge, errors.New("chunk too large"))
		return
	}
	st, err := s.Store.Append(r.PathValue("id"), body)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePutContent(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, err)
		return
	}
	ct := r.Header.Get("Content-Type")
	st, err := s.Store.SetContent(r.PathValue("id"), body, ct)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleGetContent(w http.ResponseWriter, r *http.Request) {
	st, buf, ok := s.Store.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("stream not found"))
		return
	}
	ct := st.ContentType
	if ct == "" {
		switch st.Kind {
		case store.KindHTML:
			ct = "text/html; charset=utf-8"
		case store.KindJSON:
			ct = "application/json"
		case store.KindImage:
			ct = "application/octet-stream"
		default:
			ct = "text/plain; charset=utf-8"
		}
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Seq", strconv.FormatInt(st.Seq, 10))
	w.Header().Set("X-Stream-Id", st.ID)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	subID, ch := s.Store.Subscribe(256)
	defer s.Store.Unsubscribe(subID)

	ctx := r.Context()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func readJSON(r *http.Request, dest any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	if err := dec.Decode(dest); err != nil {
		return err
	}
	return nil
}

func readBody(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	return io.ReadAll(io.LimitReader(r.Body, maxBody+1))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func withAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
