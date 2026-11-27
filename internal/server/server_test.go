package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/paran01d/agent-stage/internal/share"
	"github.com/paran01d/agent-stage/internal/store"
	"github.com/paran01d/agent-stage/web"
)

func TestHealthViewerURL(t *testing.T) {
	srv := New(store.New(), nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	res, err := http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["url"]; ok {
		t.Fatalf("url present: %v", body["url"])
	}

	srv.ViewerURL = "http://grave.tail04eb3.ts.net:9847"
	res, err = http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body = map[string]any{}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["url"] != srv.ViewerURL {
		t.Fatalf("url %v", body["url"])
	}
}

func TestHealthAndStreamLifecycle(t *testing.T) {
	srv := New(store.New(), nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	res, err := http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("health %d", res.StatusCode)
	}

	body := `{"title":"build","kind":"log"}`
	res, err = http.Post(ts.URL+"/api/v1/streams", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatalf("create %d", res.StatusCode)
	}
	var st store.Stream
	if err := json.NewDecoder(res.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}

	ares, err := http.Post(ts.URL+"/api/v1/streams/"+st.ID+"/append", "text/plain", strings.NewReader("hello\n"))
	if err != nil {
		t.Fatal(err)
	}
	ares.Body.Close()
	if ares.StatusCode != 200 {
		t.Fatalf("append %d", ares.StatusCode)
	}

	cres, err := http.Get(ts.URL + "/api/v1/streams/" + st.ID + "/content")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(cres.Body)
	cres.Body.Close()
	if string(raw) != "hello\n" {
		t.Fatalf("content %q", raw)
	}
}

func TestSessionTitle(t *testing.T) {
	st := store.New()
	created, err := st.Create(store.CreateRequest{
		Title:        "log",
		Kind:         store.KindLog,
		SessionID:    "sess-1",
		SessionTitle: "Old",
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(st, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	body := `{"session_id":"sess-1","title":"Renamed"}`
	res, err := http.Post(ts.URL+"/api/v1/session", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	got, _, ok := st.Get(created.ID)
	if !ok || got.SessionTitle != "Renamed" {
		t.Fatalf("got %+v ok=%v", got, ok)
	}

	bad, err := http.Post(ts.URL+"/api/v1/session", "application/json", strings.NewReader(`{"session_id":"sess-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	bad.Body.Close()
	if bad.StatusCode != 400 {
		t.Fatalf("expected 400, got %d", bad.StatusCode)
	}
}

func TestCleanAPI(t *testing.T) {
	st := store.New()
	running, err := st.Create(store.CreateRequest{Title: "run", Kind: store.KindLog})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(store.CreateRequest{Title: "notes", Kind: store.KindMarkdown}); err != nil {
		t.Fatal(err)
	}
	srv := New(st, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	bad, err := http.Post(ts.URL+"/api/v1/clean", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	bad.Body.Close()
	if bad.StatusCode != 400 {
		t.Fatalf("empty clean %d", bad.StatusCode)
	}
	bogus, err := http.Post(ts.URL+"/api/v1/clean", "application/json", strings.NewReader(`{"older_than":"nope"}`))
	if err != nil {
		t.Fatal(err)
	}
	bogus.Body.Close()
	if bogus.StatusCode != 400 {
		t.Fatalf("bad age %d", bogus.StatusCode)
	}

	fresh, err := http.Post(ts.URL+"/api/v1/clean", "application/json", strings.NewReader(`{"older_than":"1d"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Body.Close()
	var kept struct {
		Deleted int `json:"deleted"`
	}
	if err := json.NewDecoder(fresh.Body).Decode(&kept); err != nil {
		t.Fatal(err)
	}
	if fresh.StatusCode != 200 || kept.Deleted != 0 {
		t.Fatalf("fresh streams deleted: status %d body %+v", fresh.StatusCode, kept)
	}

	res, err := http.Post(ts.URL+"/api/v1/clean", "application/json", strings.NewReader(`{"finished":true}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var wrap struct {
		Deleted int `json:"deleted"`
		Streams []struct {
			Title string `json:"title"`
		} `json:"streams"`
	}
	if err := json.NewDecoder(res.Body).Decode(&wrap); err != nil {
		t.Fatal(err)
	}
	if wrap.Deleted != 1 || len(wrap.Streams) != 1 || wrap.Streams[0].Title != "notes" {
		t.Fatalf("clean finished: %+v", wrap)
	}
	if _, _, ok := st.Get(running.ID); !ok {
		t.Fatal("running stream removed")
	}
}

func TestSharePage(t *testing.T) {
	st := store.New()
	created, err := st.Create(store.CreateRequest{Title: "notes", Kind: store.KindText, Status: store.StatusDone})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(st, web.FS)
	srv.Shares = share.NewBook("")
	srv.PublicURL = "https://stage.example"
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	gone, err := http.Get(ts.URL + "/share")
	if err != nil {
		t.Fatal(err)
	}
	gone.Body.Close()
	if gone.StatusCode != http.StatusNotFound {
		t.Fatalf("/share %d", gone.StatusCode)
	}

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/streams/"+created.ID+"/share", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var info struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(res.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(info.URL, "https://stage.example/s/")
	page, err := http.Get(ts.URL + "/s/" + token)
	if err != nil {
		t.Fatal(err)
	}
	defer page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("share page %d", page.StatusCode)
	}
	body, _ := io.ReadAll(page.Body)
	if !strings.Contains(string(body), "agent-stage") || strings.Contains(string(body), "AES-GCM") {
		t.Fatal("share page is not the board")
	}
	if ref := page.Header.Get("Referrer-Policy"); ref != "no-referrer" {
		t.Fatalf("referrer policy %q", ref)
	}
}

func TestSSESnapshot(t *testing.T) {
	st := store.New()
	if _, err := st.Create(store.CreateRequest{Title: "one", Kind: store.KindLog}); err != nil {
		t.Fatal(err)
	}
	srv := New(st, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("content-type %s", ct)
	}

	reader := bufio.NewReader(res.Body)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := []byte(strings.TrimPrefix(line, "data: "))
		if !bytes.Contains(payload, []byte(`"snapshot"`)) {
			t.Fatalf("expected snapshot, got %s", payload)
		}
		return
	}
	t.Fatal("no snapshot event")
}
