package server

import (
	"context"
	"crypto/subtle"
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
	"sync/atomic"
	"time"

	"github.com/paran01d/agent-stage/internal/archive"
	"github.com/paran01d/agent-stage/internal/cloudlink"
	"github.com/paran01d/agent-stage/internal/store"
)

const maxBody = 8 << 20

const sessionCookie = "stage_session"

type Server struct {
	Store     *store.Store
	Web       fs.FS
	Logger    *log.Logger
	Shares    Sharer
	Cloud     cloudlink.Control
	Archive   *archive.Book
	Drive     Drive
	Token     string
	PublicURL string
	// ViewerURL is the origin printed in stream links. The local daemon
	// sets this to the Tailscale address when one is bound.
	ViewerURL string
	// WaitReady makes API calls return 503 until SetReady(true).
	// The cloud process uses this while it takes the lock and loads the board.
	WaitReady bool
	ready     atomic.Bool
	life      context.Context
	http      *http.Server
}

// Sharer mints a read link for one stream. A second call returns the same link.
type Sharer interface {
	Share(ctx context.Context, id, publicBase string) (url string, err error)
	Current(ctx context.Context, id, publicBase string) (url string, ok bool)
	Stop(ctx context.Context, id string) error
	Resolve(token string) (streamID string, ok bool)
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

func (s *Server) SetReady(ready bool) {
	s.ready.Store(ready)
}

func (s *Server) SetBaseContext(ctx context.Context) {
	s.life = ctx
	s.http.BaseContext = func(net.Listener) context.Context { return ctx }
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.http.Shutdown(ctx)
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	mux.HandleFunc("GET /api/v1/streams", s.handleList)
	mux.HandleFunc("POST /api/v1/streams", s.handleCreate)
	mux.HandleFunc("POST /api/v1/clean", s.handleClean)
	mux.HandleFunc("GET /api/v1/streams/{id}", s.handleGet)
	mux.HandleFunc("PATCH /api/v1/streams/{id}", s.handlePatch)
	mux.HandleFunc("DELETE /api/v1/streams/{id}", s.handleDelete)
	mux.HandleFunc("POST /api/v1/streams/{id}/append", s.handleAppend)
	mux.HandleFunc("PUT /api/v1/streams/{id}/content", s.handlePutContent)
	mux.HandleFunc("GET /api/v1/streams/{id}/content", s.handleGetContent)
	mux.HandleFunc("GET /api/v1/streams/{id}/share", s.handleShareGet)
	mux.HandleFunc("POST /api/v1/streams/{id}/share", s.handleShareStart)
	mux.HandleFunc("DELETE /api/v1/streams/{id}/share", s.handleShareStop)
	mux.HandleFunc("POST /api/v1/streams/{id}/save", s.handleSave)
	mux.HandleFunc("GET /api/v1/files", s.handleFilesStatus)
	mux.HandleFunc("GET /api/v1/archive", s.handleArchiveList)
	mux.HandleFunc("GET /api/v1/archive/{id}", s.handleArchiveGet)
	mux.HandleFunc("GET /api/v1/archive/{id}/content", s.handleArchiveContent)
	mux.HandleFunc("DELETE /api/v1/archive/{id}", s.handleArchiveDelete)
	mux.HandleFunc("POST /api/v1/login", s.handleLogin)
	mux.HandleFunc("GET /api/v1/cloud", s.handleCloudGet)
	mux.HandleFunc("POST /api/v1/cloud", s.handleCloudPost)
	mux.HandleFunc("DELETE /api/v1/cloud", s.handleCloudDelete)
	mux.HandleFunc("GET /api/v1/shared/{token}", s.handleSharedGet)
	mux.HandleFunc("GET /api/v1/shared/{token}/content", s.handleSharedContent)
	mux.HandleFunc("GET /api/v1/shared/{token}/events", s.handleSharedEvents)
	mux.HandleFunc("GET /api/v1/events", s.handleEvents)
	mux.HandleFunc("POST /api/v1/focus", s.handleFocus)
	mux.HandleFunc("POST /api/v1/session", s.handleSession)
	if s.Web != nil {
		fileServer := http.FileServer(http.FS(s.Web))
		mux.Handle("GET /assets/", noStore(fileServer))
		mux.HandleFunc("GET /{$}", s.handleIndex)
		mux.HandleFunc("GET /index.html", s.handleIndex)
		mux.HandleFunc("GET /s/{token}", s.handleIndex)
		mux.HandleFunc("GET /s/{token}/", s.handleIndex)
	}
	return s.guard(withAccess(mux))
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

func (s *Server) serveHTML(w http.ResponseWriter, r *http.Request, name string) {
	b, err := fs.ReadFile(s.Web, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = w.Write(b)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{
		"ok":    true,
		"ready": !s.WaitReady || s.ready.Load(),
		"pid":   os.Getpid(),
		"time":  time.Now().UTC(),
	}
	if s.ViewerURL != "" {
		body["url"] = s.ViewerURL
	}
	writeJSON(w, http.StatusOK, body)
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

func (s *Server) handleClean(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OlderThan string `json:"older_than"`
		Finished  bool   `json:"finished"`
		SessionID string `json:"session_id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	filter := store.CleanFilter{
		FinishedOnly: req.Finished,
		SessionID:    strings.TrimSpace(req.SessionID),
	}
	if strings.TrimSpace(req.OlderThan) != "" {
		d, err := store.ParseAge(req.OlderThan)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		filter.Before = time.Now().UTC().Add(-d)
	}
	if filter.Before.IsZero() && !filter.FinishedOnly {
		writeError(w, http.StatusBadRequest, errors.New("older_than or finished is required"))
		return
	}
	gone := s.Store.Clean(filter)
	out := make([]map[string]string, 0, len(gone))
	for _, st := range gone {
		if s.Shares != nil {
			_ = s.Shares.Stop(r.Context(), st.ID)
		}
		out = append(out, map[string]string{"id": st.ID, "title": st.Title})
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": len(out), "streams": out})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.Store.Delete(id) {
		writeError(w, http.StatusNotFound, errors.New("stream not found"))
		return
	}
	if s.Shares != nil {
		_ = s.Shares.Stop(r.Context(), id)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleShareGet(w http.ResponseWriter, r *http.Request) {
	if s.Shares == nil {
		writeError(w, http.StatusNotFound, errors.New("not shared"))
		return
	}
	id := r.PathValue("id")
	url, ok := s.Shares.Current(r.Context(), id, s.publicBase(r))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("not shared"))
		return
	}
	st, _, found := s.Store.Get(id)
	writeJSON(w, http.StatusOK, map[string]any{"url": url, "live": found && st.Status == store.StatusRunning})
}

func (s *Server) handleShareStart(w http.ResponseWriter, r *http.Request) {
	if s.Shares == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("run stage cloud login"))
		return
	}
	id := r.PathValue("id")
	st, _, ok := s.Store.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("stream not found"))
		return
	}
	url, err := s.Shares.Share(r.Context(), id, s.publicBase(r))
	if err != nil {
		status := http.StatusBadGateway
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(err.Error(), "cloud login") {
			status = http.StatusServiceUnavailable
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url":  url,
		"live": st.Status == store.StatusRunning,
	})
}

func (s *Server) handleShareStop(w http.ResponseWriter, r *http.Request) {
	if s.Shares == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("run stage cloud login"))
		return
	}
	if err := s.Shares.Stop(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
	id := r.PathValue("id")
	head, ok := s.Store.Head(id)
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("stream not found"))
		return
	}
	body, err := readLimited(r, s.Store.Limit(head.Kind))
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "exceeds") {
			status = http.StatusRequestEntityTooLarge
		}
		writeError(w, status, err)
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
		case store.KindAudio:
			ct = "audio/mpeg"
		case store.KindVideo:
			ct = "video/mp4"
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

func readLimited(r *http.Request, limit int) ([]byte, error) {
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, fmt.Errorf("content exceeds %d byte limit", limit)
	}
	return b, nil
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

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.WaitReady && !s.ready.Load() && !startingOpen(r) {
			writeError(w, http.StatusServiceUnavailable, errors.New("starting"))
			return
		}
		if s.needsAuth(r) && !s.authed(r) {
			writeError(w, http.StatusUnauthorized, errors.New("unauthorized"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func startingOpen(r *http.Request) bool {
	if r.URL.Path == "/api/v1/health" {
		return true
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/v1/login" {
		return true
	}
	if r.Method != http.MethodGet {
		return false
	}
	p := r.URL.Path
	return p == "/" || p == "/index.html" || strings.HasPrefix(p, "/assets/") || strings.HasPrefix(p, "/s/")
}

func (s *Server) needsAuth(r *http.Request) bool {
	if s.Token == "" {
		return false
	}
	p := r.URL.Path
	if p == "/api/v1/health" {
		return false
	}
	if r.Method == http.MethodPost && p == "/api/v1/login" {
		return false
	}
	if strings.HasPrefix(p, "/api/v1/shared/") {
		return false
	}
	if r.Method == http.MethodGet && (p == "/" || p == "/index.html" || strings.HasPrefix(p, "/assets/") || strings.HasPrefix(p, "/s/")) {
		return false
	}
	return true
}

func (s *Server) authed(r *http.Request) bool {
	if subtle.ConstantTimeCompare([]byte(bearerToken(r)), []byte(s.Token)) == 1 {
		return true
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.Token)) == 1
}

func bearerToken(r *http.Request) string {
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, prefix) {
		return strings.TrimSpace(h[len(prefix):])
	}
	return ""
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.Token == "" {
		writeError(w, http.StatusNotFound, errors.New("login is not enabled"))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if subtle.ConstantTimeCompare([]byte(req.Token), []byte(s.Token)) != 1 {
		writeError(w, http.StatusUnauthorized, errors.New("unauthorized"))
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    s.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secureCookie(r),
		MaxAge:   30 * 24 * 3600,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func secureCookie(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) publicBase(r *http.Request) string {
	if s.PublicURL != "" {
		return strings.TrimRight(s.PublicURL, "/")
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if proto == "" {
		if r.TLS != nil {
			proto = "https"
		} else {
			proto = "http"
		}
	}
	return proto + "://" + r.Host
}

func (s *Server) sharedStream(w http.ResponseWriter, r *http.Request) (store.Stream, []byte, bool) {
	if s.Shares == nil {
		writeError(w, http.StatusNotFound, errors.New("not shared"))
		return store.Stream{}, nil, false
	}
	id, ok := s.Shares.Resolve(r.PathValue("token"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("share not found"))
		return store.Stream{}, nil, false
	}
	st, body, ok := s.Store.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("stream not found"))
		return store.Stream{}, nil, false
	}
	return st, body, true
}

func (s *Server) handleSharedGet(w http.ResponseWriter, r *http.Request) {
	st, _, ok := s.sharedStream(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleSharedContent(w http.ResponseWriter, r *http.Request) {
	st, body, ok := s.sharedStream(w, r)
	if !ok {
		return
	}
	ct := st.ContentType
	if ct == "" {
		ct = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Seq", strconv.FormatInt(st.Seq, 10))
	w.Header().Set("X-Stream-Id", st.ID)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

func (s *Server) handleSharedEvents(w http.ResponseWriter, r *http.Request) {
	st, _, ok := s.sharedStream(w, r)
	if !ok {
		return
	}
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
		case ev, open := <-ch:
			if !open {
				return
			}
			filtered, keep := filterShareEvent(ev, st.ID)
			if !keep {
				continue
			}
			b, err := json.Marshal(filtered)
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

func filterShareEvent(ev store.Event, id string) (store.Event, bool) {
	if ev.Type == store.EventSnapshot {
		var one []store.Stream
		for _, st := range ev.Streams {
			if st.ID == id {
				one = append(one, st)
			}
		}
		ev.Streams = one
		return ev, true
	}
	if ev.Type == store.EventFocus {
		return ev, false
	}
	if ev.StreamID == id {
		return ev, true
	}
	if ev.Stream != nil && ev.Stream.ID == id {
		return ev, true
	}
	return ev, false
}

func (s *Server) handleCloudGet(w http.ResponseWriter, r *http.Request) {
	if s.Cloud == nil {
		writeError(w, http.StatusNotFound, errors.New("cloud pump is not running"))
		return
	}
	writeJSON(w, http.StatusOK, s.Cloud.Status())
}

func (s *Server) handleCloudPost(w http.ResponseWriter, r *http.Request) {
	if s.Cloud == nil {
		writeError(w, http.StatusNotFound, errors.New("cloud pump is not running"))
		return
	}
	var link cloudlink.Link
	if err := readJSON(r, &link); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ctx := s.life
	if ctx == nil {
		ctx = context.Background()
	}
	s.Cloud.Configure(ctx, link)
	writeJSON(w, http.StatusOK, s.Cloud.Status())
}

func (s *Server) handleCloudDelete(w http.ResponseWriter, r *http.Request) {
	if s.Cloud == nil {
		writeError(w, http.StatusNotFound, errors.New("cloud pump is not running"))
		return
	}
	s.Cloud.Stop()
	w.WriteHeader(http.StatusNoContent)
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
