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

	"github.com/paran01d/agent-stage/internal/store"
)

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
