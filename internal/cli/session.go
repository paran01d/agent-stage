package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/paran01d/agent-stage/internal/store"
)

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
		GeneratedTitle string `json:"generated_title"`
		SessionSummary string `json:"session_summary"`
	}
	if json.Unmarshal(raw, &wrap) != nil {
		return ""
	}
	if t := strings.TrimSpace(wrap.GeneratedTitle); t != "" {
		return t
	}
	return strings.TrimSpace(wrap.SessionSummary)
}

func shortSession(id string) string {
	id = strings.TrimSpace(id)
	if len(id) <= 10 {
		return id
	}
	return id[:8]
}
