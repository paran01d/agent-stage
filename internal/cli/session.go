package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/paran01d/agent-stage/internal/store"
)

const grokTitlePoll = time.Second

type session struct {
	ID    string
	Title string
}

func detectSession() session {
	id := firstEnv("AGENT_STAGE_SESSION", "GROK_SESSION_ID", "CLAUDE_SESSION_ID")
	title := os.Getenv("AGENT_STAGE_SESSION_TITLE")
	if title == "" {
		title = grokSessionTitle(id)
	}
	if title == "" && id != "" {
		title = shortSession(id)
	}
	return session{ID: id, Title: title}
}

func resolveSession(id, title string) session {
	s := detectSession()
	if id != "" {
		s.ID = id
	}
	if title != "" {
		s.Title = title
	}
	if s.Title == "" {
		s.Title = grokSessionTitle(s.ID)
	}
	if s.Title == "" && s.ID != "" {
		s.Title = shortSession(s.ID)
	}
	return s
}

func applySession(req *store.CreateRequest, s session) {
	if s.ID == "" {
		return
	}
	req.SessionID = s.ID
	req.SessionTitle = s.Title
	if req.Meta == nil {
		req.Meta = map[string]string{}
	}
	req.Meta["session_id"] = s.ID
	if s.Title != "" {
		req.Meta["session_title"] = s.Title
	}
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func watchGrokSessionTitles(ctx context.Context, st *store.Store) {
	syncGrokSessionTitles(st)
	t := time.NewTicker(grokTitlePoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			syncGrokSessionTitles(st)
		}
	}
}

func syncGrokSessionTitles(st *store.Store) {
	if st == nil {
		return
	}
	seen := map[string]struct{}{}
	for _, s := range st.List() {
		id := s.SessionID
		if id == "" && s.Meta != nil {
			id = s.Meta["session_id"]
		}
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		title := grokSessionTitle(id)
		if title == "" {
			continue
		}
		st.SetSessionTitle(id, title)
	}
}

func grokSessionTitle(id string) string {
	if id == "" {
		return ""
	}
	home := os.Getenv("GROK_HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = filepath.Join(h, ".grok")
	}
	matches, err := filepath.Glob(filepath.Join(home, "sessions", "*", id, "summary.json"))
	if err != nil || len(matches) == 0 {
		return ""
	}
	raw, err := os.ReadFile(matches[0])
	if err != nil {
		return ""
	}
	var wrap struct {
		Title          string `json:"title"`
		GeneratedTitle string `json:"generated_title"`
		SessionSummary string `json:"session_summary"`
	}
	if json.Unmarshal(raw, &wrap) != nil {
		return ""
	}
	for _, t := range []string{wrap.Title, wrap.GeneratedTitle, wrap.SessionSummary} {
		if s := strings.TrimSpace(t); s != "" {
			return s
		}
	}
	return ""
}

func shortSession(id string) string {
	id = strings.TrimSpace(id)
	if len(id) <= 10 {
		return id
	}
	return id[:8]
}
