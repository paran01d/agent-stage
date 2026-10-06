package share

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paran01d/agent-stage/internal/server"
	"github.com/paran01d/agent-stage/internal/store"
)

func TestShareAPIPublishesOnceAndReusesTheLink(t *testing.T) {
	st := store.New()
	created, err := st.Create(store.CreateRequest{Title: "notes", Kind: store.KindText, Status: store.StatusDone})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetContent(created.ID, []byte("pane-secret\n"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	srv := server.New(st, nil)

	var mu sync.Mutex
	var bodies [][]byte
	ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(ntfy.Close)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	srv.Shares = &Sharer{
		StageURL:   ts.URL,
		Ntfy:       ntfy.URL,
		ViewerPage: "https://litter.catbox.moe/a.html",
		Every:      time.Hour,
	}

	missing, err := http.Get(ts.URL + "/api/v1/streams/" + created.ID + "/share")
	if err != nil {
		t.Fatal(err)
	}
	missing.Body.Close()
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("before share %d", missing.StatusCode)
	}

	res, err := http.Post(ts.URL+"/api/v1/streams/"+created.ID+"/share", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("share %d %s", res.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "https://litter.catbox.moe/a.html#") || !strings.Contains(string(raw), "k=") {
		t.Fatalf("body %s", raw)
	}
	mu.Lock()
	if len(bodies) != 1 || strings.Contains(string(bodies[0]), "pane-secret") {
		t.Fatalf("published %d bodies, first %q", len(bodies), bodies)
	}
	mu.Unlock()

	again, err := http.Post(ts.URL+"/api/v1/streams/"+created.ID+"/share", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	againRaw, _ := io.ReadAll(again.Body)
	again.Body.Close()
	if string(againRaw) != string(raw) {
		t.Fatalf("second share %s", againRaw)
	}
	mu.Lock()
	n := len(bodies)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("published %d times", n)
	}

	got, err := http.Get(ts.URL + "/api/v1/streams/" + created.ID + "/share")
	if err != nil {
		t.Fatal(err)
	}
	gotRaw, _ := io.ReadAll(got.Body)
	got.Body.Close()
	if string(gotRaw) != string(raw) {
		t.Fatalf("get %s", gotRaw)
	}
}
