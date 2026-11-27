package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/paran01d/agent-stage/internal/client"
)

func TestViewerBasePrefersHealthURL(t *testing.T) {
	const viewer = "http://grave.tail04eb3.ts.net:9847/"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "url": viewer})
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	c := client.New(ts.URL)
	if got := viewerBase(context.Background(), c); got != strings.TrimRight(viewer, "/") {
		t.Fatalf("base %s", got)
	}
	got := streamLink(context.Background(), c, "sess", "s_abc")
	want := "http://grave.tail04eb3.ts.net:9847/#g=sess&s=s_abc"
	if got != want {
		t.Fatalf("link %s", got)
	}
}

func TestViewerBaseFallsBackWhenHealthOmitsURL(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	c := client.New(ts.URL)
	if got := viewerBase(context.Background(), c); got != c.BaseURL {
		t.Fatalf("base %s want %s", got, c.BaseURL)
	}
	got := streamLink(context.Background(), c, "", "s_abc")
	want := c.BaseURL + "/#s=s_abc"
	if got != want {
		t.Fatalf("link %s", got)
	}
}
