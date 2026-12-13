package store

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
)

type Kind string

const (
	KindLog      Kind = "log"
	KindMarkdown Kind = "markdown"
	KindHTML     Kind = "html"
	KindJSON     Kind = "json"
	KindImage    Kind = "image"
	KindAudio    Kind = "audio"
	KindVideo    Kind = "video"
	KindURL      Kind = "url"
	KindText     Kind = "text"
	KindDiff     Kind = "diff"
)

// Media reports kinds whose body is a file the window plays or shows,
// rather than text that can be trimmed on a newline.
func (k Kind) Media() bool {
	return k == KindImage || k == KindAudio || k == KindVideo
}

func ParseKind(s string) (Kind, error) {
	k := Kind(strings.ToLower(strings.TrimSpace(s)))
	switch k {
	case KindLog, KindMarkdown, KindHTML, KindJSON, KindImage, KindAudio, KindVideo, KindURL, KindText, KindDiff:
		return k, nil
	case "":
		return KindLog, nil
	default:
		return "", fmt.Errorf("unknown kind %q", s)
	}
}

type Status string

const (
	StatusRunning Status = "running"
	StatusDone    Status = "done"
	StatusError   Status = "error"
)

type Stream struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Kind         Kind              `json:"kind"`
	Status       Status            `json:"status"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
	ExitCode     *int              `json:"exit_code,omitempty"`
	Seq          int64             `json:"seq"`
	Bytes        int               `json:"bytes"`
	Truncated    bool              `json:"truncated,omitempty"`
	ContentType  string            `json:"content_type,omitempty"`
	SessionID    string            `json:"session_id,omitempty"`
	SessionTitle string            `json:"session_title,omitempty"`
	Meta         map[string]string `json:"meta,omitempty"`
}

func (s Stream) Clone() Stream {
	out := s
	if s.ExitCode != nil {
		v := *s.ExitCode
		out.ExitCode = &v
	}
	if s.Meta != nil {
		out.Meta = make(map[string]string, len(s.Meta))
		for k, v := range s.Meta {
			out.Meta[k] = v
		}
	}
	return out
}

type EventType string

const (
	EventSnapshot EventType = "snapshot"
	EventCreated  EventType = "created"
	EventUpdated  EventType = "updated"
	EventAppend   EventType = "append"
	EventClosed   EventType = "closed"
	EventDeleted  EventType = "deleted"
	EventFocus    EventType = "focus"
	EventSession  EventType = "session"
)

type Event struct {
	Type         EventType `json:"type"`
	Seq          int64     `json:"seq,omitempty"`
	StreamID     string    `json:"stream_id,omitempty"`
	SessionID    string    `json:"session_id,omitempty"`
	SessionTitle string    `json:"session_title,omitempty"`
	Stream       *Stream   `json:"stream,omitempty"`
	Data         string    `json:"data,omitempty"`
	ExitCode     *int      `json:"exit_code,omitempty"`
	Streams      []Stream  `json:"streams,omitempty"`
	Viewers      int       `json:"viewers,omitempty"`
}

type CreateRequest struct {
	ID           string            `json:"id,omitempty"`
	Title        string            `json:"title"`
	Kind         Kind              `json:"kind"`
	Status       Status            `json:"status,omitempty"`
	ContentType  string            `json:"content_type,omitempty"`
	SessionID    string            `json:"session_id,omitempty"`
	SessionTitle string            `json:"session_title,omitempty"`
	Meta         map[string]string `json:"meta,omitempty"`
}

type PatchRequest struct {
	Title    *string           `json:"title,omitempty"`
	Status   *Status           `json:"status,omitempty"`
	ExitCode *int              `json:"exit_code,omitempty"`
	Meta     map[string]string `json:"meta,omitempty"`
}

type rec struct {
	meta Stream
	buf  []byte
}

type Store struct {
	mu         sync.Mutex
	streams    map[string]*rec
	order      []string
	subs       map[int]chan Event
	nextSub    int
	maxBytes   int
	maxMedia   int
	maxStreams int
	dir        string
}

const (
	DefaultMaxBytes      = 8 << 20
	DefaultMaxMediaBytes = 32 << 20
	DefaultMaxStreams    = 100
)

func New() *Store {
	return &Store{
		streams:    make(map[string]*rec),
		subs:       make(map[int]chan Event),
		maxBytes:   DefaultMaxBytes,
		maxMedia:   DefaultMaxMediaBytes,
		maxStreams: DefaultMaxStreams,
	}
}

// Limit is the maximum body size for a stream of this kind.
// Text stays at 8 MiB. Image, audio, and video may be 32 MiB.
func (s *Store) Limit(k Kind) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limitFor(k)
}

func (s *Store) limitFor(k Kind) int {
	if k.Media() {
		if s.maxMedia > 0 {
			return s.maxMedia
		}
		return DefaultMaxMediaBytes
	}
	if s.maxBytes > 0 {
		return s.maxBytes
	}
	return DefaultMaxBytes
}

func (s *Store) Create(req CreateRequest) (Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = newID()
	}
	if _, exists := s.streams[id]; exists {
		return Stream{}, fmt.Errorf("stream %s already exists", id)
	}
	kind := req.Kind
	if kind == "" {
		kind = KindLog
	}
	status := req.Status
	if status == "" {
		if kind == KindLog {
			status = StatusRunning
		} else {
			status = StatusDone
		}
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = string(kind)
	}
	now := time.Now().UTC()
	st := Stream{
		ID:           id,
		Title:        title,
		Kind:         kind,
		Status:       status,
		CreatedAt:    now,
		UpdatedAt:    now,
		ContentType:  req.ContentType,
		SessionID:    strings.TrimSpace(req.SessionID),
		SessionTitle: strings.TrimSpace(req.SessionTitle),
		Meta:         cloneMeta(req.Meta),
	}
	s.evictLocked()
	s.streams[id] = &rec{meta: st}
	s.order = append(s.order, id)
	s.persistMetaLocked(st)
	s.persistIndexLocked()
	out := st.Clone()
	s.broadcastLocked(Event{Type: EventCreated, StreamID: id, Stream: &out})
	if st.SessionID != "" && st.SessionTitle != "" {
		s.setSessionTitleLocked(st.SessionID, st.SessionTitle)
	}
	return out, nil
}

func (s *Store) Head(id string) (Stream, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.streams[id]
	if !ok {
		return Stream{}, false
	}
	return r.meta.Clone(), true
}

func (s *Store) Get(id string) (Stream, []byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.streams[id]
	if !ok {
		return Stream{}, nil, false
	}
	buf := make([]byte, len(r.buf))
	copy(buf, r.buf)
	return r.meta.Clone(), buf, true
}

func (s *Store) List() []Stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Stream, 0, len(s.order))
	for _, id := range s.order {
		if r, ok := s.streams[id]; ok {
			out = append(out, r.meta.Clone())
		}
	}
	return out
}

func (s *Store) Append(id string, data []byte) (Stream, error) {
	if len(data) == 0 {
		s.mu.Lock()
		defer s.mu.Unlock()
		r, ok := s.streams[id]
		if !ok {
			return Stream{}, fmt.Errorf("stream %s not found", id)
		}
		return r.meta.Clone(), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.streams[id]
	if !ok {
		return Stream{}, fmt.Errorf("stream %s not found", id)
	}
	r.buf = append(r.buf, data...)
	rewrote := false
	if len(r.buf) > s.maxBytes {
		drop := len(r.buf) - s.maxBytes
		if i := indexByteFrom(r.buf, '\n', drop); i >= 0 && i < len(r.buf)-1 {
			drop = i + 1
		}
		r.buf = r.buf[drop:]
		r.meta.Truncated = true
		rewrote = true
	}
	r.meta.Seq++
	r.meta.Bytes = len(r.buf)
	r.meta.UpdatedAt = time.Now().UTC()
	if rewrote {
		s.persistBodyLocked(id, r.buf)
	} else {
		s.persistAppendLocked(id, data)
	}
	s.persistMetaLocked(r.meta)
	out := r.meta.Clone()
	s.broadcastLocked(Event{
		Type:     EventAppend,
		Seq:      out.Seq,
		StreamID: id,
		Stream:   &out,
		Data:     string(data),
	})
	return out, nil
}

func (s *Store) SetContent(id string, data []byte, contentType string) (Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.streams[id]
	if !ok {
		return Stream{}, fmt.Errorf("stream %s not found", id)
	}
	if limit := s.limitFor(r.meta.Kind); len(data) > limit {
		return Stream{}, fmt.Errorf("content exceeds %d byte limit", limit)
	}
	r.buf = append(r.buf[:0], data...)
	r.meta.Seq++
	r.meta.Bytes = len(r.buf)
	r.meta.UpdatedAt = time.Now().UTC()
	if contentType != "" {
		r.meta.ContentType = contentType
	}
	s.persistBodyLocked(id, r.buf)
	s.persistMetaLocked(r.meta)
	out := r.meta.Clone()
	s.broadcastLocked(Event{
		Type:     EventUpdated,
		Seq:      out.Seq,
		StreamID: id,
		Stream:   &out,
	})
	return out, nil
}

func (s *Store) Patch(id string, req PatchRequest) (Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.streams[id]
	if !ok {
		return Stream{}, fmt.Errorf("stream %s not found", id)
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title != "" {
			r.meta.Title = title
		}
	}
	if req.Status != nil {
		r.meta.Status = *req.Status
	}
	if req.ExitCode != nil {
		v := *req.ExitCode
		r.meta.ExitCode = &v
		if r.meta.Status == StatusRunning {
			if v == 0 {
				r.meta.Status = StatusDone
			} else {
				r.meta.Status = StatusError
			}
		}
	}
	if req.Meta != nil {
		if r.meta.Meta == nil {
			r.meta.Meta = map[string]string{}
		}
		for k, v := range req.Meta {
			r.meta.Meta[k] = v
		}
	}
	r.meta.UpdatedAt = time.Now().UTC()
	s.persistMetaLocked(r.meta)
	out := r.meta.Clone()
	s.broadcastLocked(Event{Type: EventUpdated, StreamID: id, Stream: &out})
	return out, nil
}

func (s *Store) Close(id string, exitCode int) (Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.streams[id]
	if !ok {
		return Stream{}, fmt.Errorf("stream %s not found", id)
	}
	code := exitCode
	r.meta.ExitCode = &code
	if exitCode == 0 {
		r.meta.Status = StatusDone
	} else {
		r.meta.Status = StatusError
	}
	r.meta.UpdatedAt = time.Now().UTC()
	s.persistMetaLocked(r.meta)
	out := r.meta.Clone()
	s.broadcastLocked(Event{
		Type:     EventClosed,
		StreamID: id,
		Stream:   &out,
		ExitCode: &code,
	})
	return out, nil
}

func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteLocked(id)
}

func (s *Store) deleteLocked(id string) bool {
	if _, ok := s.streams[id]; !ok {
		return false
	}
	delete(s.streams, id)
	filtered := s.order[:0]
	for _, existing := range s.order {
		if existing != id {
			filtered = append(filtered, existing)
		}
	}
	s.order = filtered
	s.persistRemoveLocked(id)
	s.persistIndexLocked()
	s.broadcastLocked(Event{Type: EventDeleted, StreamID: id})
	return true
}

// CleanFilter selects streams to remove.
// Before matches streams whose last activity is strictly earlier than that instant.
// FinishedOnly keeps streams that are still running.
// At least one of Before or FinishedOnly is required; an empty filter removes nothing.
type CleanFilter struct {
	Before       time.Time
	FinishedOnly bool
	SessionID    string
}

// Clean removes matching streams and returns the ones it removed.
// Activity is UpdatedAt, so a command that is still writing stays, and a
// stream stuck on "running" with no recent output does not.
func (s *Store) Clean(f CleanFilter) []Stream {
	if f.Before.IsZero() && !f.FinishedOnly {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := append([]string(nil), s.order...)
	var gone []Stream
	for _, id := range ids {
		r, ok := s.streams[id]
		if !ok {
			continue
		}
		if f.SessionID != "" && streamSessionID(r.meta) != f.SessionID {
			continue
		}
		if f.FinishedOnly && r.meta.Status == StatusRunning {
			continue
		}
		if !f.Before.IsZero() && !activityTime(r.meta).Before(f.Before) {
			continue
		}
		out := r.meta.Clone()
		if s.deleteLocked(id) {
			gone = append(gone, out)
		}
	}
	return gone
}

func activityTime(st Stream) time.Time {
	if !st.UpdatedAt.IsZero() {
		return st.UpdatedAt
	}
	return st.CreatedAt
}

func (s *Store) Subscribe(buf int) (int, <-chan Event) {
	if buf < 256 {
		buf = 256
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextSub++
	id := s.nextSub
	ch := make(chan Event, buf)
	s.subs[id] = ch
	streams := make([]Stream, 0, len(s.order))
	for _, sid := range s.order {
		if r, ok := s.streams[sid]; ok {
			streams = append(streams, r.meta.Clone())
		}
	}
	ch <- Event{Type: EventSnapshot, Streams: streams}
	return id, ch
}

func (s *Store) Unsubscribe(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch, ok := s.subs[id]; ok {
		delete(s.subs, id)
		close(ch)
	}
}

func streamSessionID(st Stream) string {
	if st.SessionID != "" {
		return st.SessionID
	}
	if st.Meta != nil {
		return st.Meta["session_id"]
	}
	return ""
}

func (s *Store) SetSessionTitle(sessionID, title string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setSessionTitleLocked(sessionID, title)
}

func (s *Store) setSessionTitleLocked(sessionID, title string) int {
	sessionID = strings.TrimSpace(sessionID)
	title = strings.TrimSpace(title)
	if sessionID == "" || title == "" {
		return 0
	}
	n := 0
	var sample *Stream
	for _, id := range s.order {
		r, ok := s.streams[id]
		if !ok || streamSessionID(r.meta) != sessionID {
			continue
		}
		metaTitle := ""
		if r.meta.Meta != nil {
			metaTitle = r.meta.Meta["session_title"]
		}
		if r.meta.SessionTitle == title && metaTitle == title && r.meta.SessionID == sessionID {
			continue
		}
		r.meta.SessionID = sessionID
		r.meta.SessionTitle = title
		if r.meta.Meta == nil {
			r.meta.Meta = map[string]string{}
		}
		r.meta.Meta["session_id"] = sessionID
		r.meta.Meta["session_title"] = title
		s.persistMetaLocked(r.meta)
		n++
		if sample == nil {
			out := r.meta.Clone()
			sample = &out
		}
	}
	if n > 0 {
		s.broadcastLocked(Event{
			Type:         EventSession,
			SessionID:    sessionID,
			SessionTitle: title,
			Stream:       sample,
		})
	}
	return n
}

func (s *Store) Focus(streamID, sessionID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.subs)
	s.broadcastLocked(Event{
		Type:      EventFocus,
		StreamID:  streamID,
		SessionID: sessionID,
		Viewers:   n,
	})
	return n
}

func (s *Store) broadcastLocked(ev Event) {
	for _, ch := range s.subs {
		select {
		case ch <- ev:
		default:
			// Slow subscribers skip this event; the UI resyncs on seq gaps.
		}
	}
}

func (s *Store) evictLocked() {
	for len(s.streams) >= s.maxStreams {
		var victim string
		for _, id := range s.order {
			if r, ok := s.streams[id]; ok && r.meta.Status != StatusRunning {
				victim = id
				break
			}
		}
		if victim == "" {
			if len(s.order) == 0 {
				return
			}
			victim = s.order[0]
		}
		if !s.deleteLocked(victim) {
			return
		}
	}
}

func newID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("s_%d", time.Now().UnixNano())
	}
	return "s_" + hex.EncodeToString(b[:])
}

func cloneMeta(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func indexByteFrom(b []byte, c byte, start int) int {
	if start < 0 {
		start = 0
	}
	if start >= len(b) {
		return -1
	}
	for i := start; i < len(b); i++ {
		if b[i] == c {
			return i
		}
	}
	return -1
}
