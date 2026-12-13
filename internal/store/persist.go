package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

func Open(dir string) (*Store, error) {
	s := New()
	if dir == "" {
		return s, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s.dir = dir
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	byID := map[string]*rec{}
	for _, ent := range entries {
		if !ent.IsDir() || !safeID(ent.Name()) {
			continue
		}
		r, ok := readStreamDir(filepath.Join(s.dir, ent.Name()), s.maxBytes, s.maxMedia)
		if !ok {
			continue
		}
		byID[r.meta.ID] = r
	}
	order := readIndex(filepath.Join(s.dir, "index.json"))
	seen := map[string]struct{}{}
	for _, id := range order {
		r, ok := byID[id]
		if !ok {
			continue
		}
		s.streams[id] = r
		s.order = append(s.order, id)
		seen[id] = struct{}{}
	}
	for id, r := range byID {
		if _, ok := seen[id]; ok {
			continue
		}
		s.streams[id] = r
		s.order = append(s.order, id)
	}
	return nil
}

func readStreamDir(dir string, maxBytes, maxMedia int) (*rec, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil, false
	}
	var st Stream
	if err := json.Unmarshal(raw, &st); err != nil || st.ID == "" {
		return nil, false
	}
	body, err := os.ReadFile(filepath.Join(dir, "body"))
	if err != nil && !os.IsNotExist(err) {
		return nil, false
	}
	limit := maxBytes
	if st.Kind.Media() {
		limit = maxMedia
	}
	if limit <= 0 {
		limit = DefaultMaxBytes
		if st.Kind.Media() {
			limit = DefaultMaxMediaBytes
		}
	}
	if len(body) > limit {
		if st.Kind.Media() {
			body = nil
		} else {
			drop := len(body) - limit
			if i := indexByteFrom(body, '\n', drop); i >= 0 && i < len(body)-1 {
				drop = i + 1
			}
			body = body[drop:]
		}
		st.Truncated = true
	}
	st.Bytes = len(body)
	return &rec{meta: st, buf: body}, true
}

func readIndex(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var order []string
	if err := json.Unmarshal(raw, &order); err != nil {
		return nil
	}
	return order
}

func (s *Store) persistMetaLocked(st Stream) {
	if s.dir == "" || !safeID(st.ID) {
		return
	}
	dir := filepath.Join(s.dir, st.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "meta.json"), b, 0o644)
}

func (s *Store) persistAppendLocked(id string, data []byte) {
	if s.dir == "" || !safeID(id) || len(data) == 0 {
		return
	}
	dir := filepath.Join(s.dir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "body"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.Write(data)
	_ = f.Close()
}

func (s *Store) persistBodyLocked(id string, data []byte) {
	if s.dir == "" || !safeID(id) {
		return
	}
	dir := filepath.Join(s.dir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "body"), data, 0o644)
}

func (s *Store) persistRemoveLocked(id string) {
	if s.dir == "" || !safeID(id) {
		return
	}
	_ = os.RemoveAll(filepath.Join(s.dir, id))
}

func (s *Store) persistIndexLocked() {
	if s.dir == "" {
		return
	}
	b, err := json.Marshal(s.order)
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(s.dir, "index.json"), b, 0o644)
}

func safeID(id string) bool {
	if id == "" || len(id) > 80 || strings.Contains(id, "..") {
		return false
	}
	for _, r := range id {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}
