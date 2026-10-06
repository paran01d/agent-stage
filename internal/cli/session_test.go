package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/paran01d/agent-stage/internal/store"
)

func TestGrokSessionTitlePrefersGenerated(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GROK_HOME", home)
	writeSummary(t, home, "sess-1", map[string]any{
		"generated_title": "Manual name",
		"session_summary": "Auto summary",
		"title_is_manual": true,
	})
	if got := grokSessionTitle("sess-1"); got != "Manual name" {
		t.Fatalf("got %q", got)
	}
}

func TestGrokSessionTitleFallsBackToSummary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GROK_HOME", home)
	writeSummary(t, home, "sess-2", map[string]any{
		"session_summary": "Just a summary",
	})
	if got := grokSessionTitle("sess-2"); got != "Just a summary" {
		t.Fatalf("got %q", got)
	}
}

func TestSyncGrokSessionTitlesRenamesGroup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GROK_HOME", home)
	writeSummary(t, home, "sess-1", map[string]any{
		"generated_title": "Old Grok title",
	})
	st := store.New()
	created, err := st.Create(store.CreateRequest{
		Title:        "log",
		Kind:         store.KindLog,
		SessionID:    "sess-1",
		SessionTitle: "Old Grok title",
	})
	if err != nil {
		t.Fatal(err)
	}
	writeSummary(t, home, "sess-1", map[string]any{
		"generated_title": "Renamed in Grok",
		"title_is_manual": true,
	})
	syncGrokSessionTitles(st)
	got, _, ok := st.Get(created.ID)
	if !ok || got.SessionTitle != "Renamed in Grok" {
		t.Fatalf("got %+v ok=%v", got, ok)
	}
}

func writeSummary(t *testing.T, home, id string, body map[string]any) {
	t.Helper()
	dir := filepath.Join(home, "sessions", "%2Ftmp%2Fproj", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "summary.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}
