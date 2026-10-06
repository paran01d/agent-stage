package share

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/paran01d/agent-stage/internal/server"
	"github.com/paran01d/agent-stage/internal/store"
)

type capture struct {
	mu       sync.Mutex
	bodies   [][]byte
	titles   []string
	markdown []bool
	failAt   int32
	calls    atomic.Int32
}

func (c *capture) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	n := c.calls.Add(1)
	if c.failAt > 0 && n == c.failAt {
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	}
	c.mu.Lock()
	c.bodies = append(c.bodies, append([]byte(nil), body...))
	c.titles = append(c.titles, r.Header.Get("Title"))
	c.markdown = append(c.markdown, r.Header.Get("Markdown") == "yes")
	c.mu.Unlock()
	if r.Header.Get("Priority") != "min" {
		http.Error(w, "priority", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (c *capture) wait(t *testing.T, n int) [][]byte {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		if len(c.bodies) >= n {
			out := append([][]byte(nil), c.bodies...)
			c.mu.Unlock()
			return out
		}
		c.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t.Fatalf("got %d publishes, want %d: %q", len(c.bodies), n, c.bodies)
	return nil
}

func TestFollowBatchesLiveLog(t *testing.T) {
	st := store.New()
	created, err := st.Create(store.CreateRequest{Title: "build", Kind: store.KindLog})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(st, nil).Handler())
	t.Cleanup(srv.Close)

	capd := &capture{}
	ntfy := httptest.NewServer(http.HandlerFunc(capd.handler))
	t.Cleanup(ntfy.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- Follow(ctx, Options{
			StageURL: srv.URL,
			StreamID: created.ID,
			Every:    80 * time.Millisecond,
			Pub:      &Publisher{BaseURL: ntfy.URL, Topic: "stgtest"},
		})
	}()

	first := capd.wait(t, 1)
	if string(first[0]) != "(no output yet)\n" {
		t.Fatalf("snapshot %q", first[0])
	}

	if _, err := st.Append(created.ID, []byte("aaa\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(created.ID, []byte("bbb\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(25 * time.Millisecond)
	capd.mu.Lock()
	early := len(capd.bodies)
	capd.mu.Unlock()
	if early != 1 {
		t.Fatalf("published %d times before the interval", early)
	}

	got := capd.wait(t, 2)
	if string(got[1]) != "aaa\nbbb\n" {
		t.Fatalf("batch %q", got[1])
	}
	if _, err := st.Close(created.ID, 0); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("follow did not return after close")
	}
	final := capd.wait(t, 3)
	if string(final[2]) != "[exited 0]\n" {
		t.Fatalf("exit batch %q", final[2])
	}
}

func TestFollowRetriesFailedPublish(t *testing.T) {
	st := store.New()
	created, err := st.Create(store.CreateRequest{Title: "build", Kind: store.KindLog})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(st, nil).Handler())
	t.Cleanup(srv.Close)

	capd := &capture{failAt: 2}
	ntfy := httptest.NewServer(http.HandlerFunc(capd.handler))
	t.Cleanup(ntfy.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = Follow(ctx, Options{
			StageURL: srv.URL,
			StreamID: created.ID,
			Every:    40 * time.Millisecond,
			Pub:      &Publisher{BaseURL: ntfy.URL, Topic: "stgtest"},
			OnError:  func(error) {},
		})
	}()

	capd.wait(t, 1)
	if _, err := st.Append(created.ID, []byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	got := capd.wait(t, 2)
	if string(got[1]) != "hello\n" {
		t.Fatalf("retried body %q", got[1])
	}
	if capd.calls.Load() < 3 {
		t.Fatalf("calls=%d, want the failed attempt plus a retry", capd.calls.Load())
	}
	cancel()
}

func TestFollowPublishesLatestDocument(t *testing.T) {
	st := store.New()
	created, err := st.Create(store.CreateRequest{
		Title:  "plan",
		Kind:   store.KindMarkdown,
		Status: store.StatusRunning,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetContent(created.ID, []byte("v1"), "text/markdown"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(st, nil).Handler())
	t.Cleanup(srv.Close)

	capd := &capture{}
	ntfy := httptest.NewServer(http.HandlerFunc(capd.handler))
	t.Cleanup(ntfy.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = Follow(ctx, Options{
			StageURL: srv.URL,
			StreamID: created.ID,
			Every:    80 * time.Millisecond,
			Pub:      &Publisher{BaseURL: ntfy.URL, Topic: "stgdoc"},
		})
	}()

	first := capd.wait(t, 1)
	if string(first[0]) != "v1" {
		t.Fatalf("snapshot %q", first[0])
	}
	capd.mu.Lock()
	md := capd.markdown[0]
	title := capd.titles[0]
	capd.mu.Unlock()
	if !md || title != "plan" {
		t.Fatalf("markdown=%v title=%q", md, title)
	}

	if _, err := st.SetContent(created.ID, []byte("v2"), "text/markdown"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetContent(created.ID, []byte("v3"), "text/markdown"); err != nil {
		t.Fatal(err)
	}
	got := capd.wait(t, 2)
	if string(got[1]) != "v3" {
		t.Fatalf("update %q", got[1])
	}
	cancel()
}

func TestFollowStopsWhenCLIClosesLog(t *testing.T) {
	st := store.New()
	created, err := st.Create(store.CreateRequest{Title: "build", Kind: store.KindLog})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(st, nil).Handler())
	t.Cleanup(srv.Close)

	capd := &capture{}
	ntfy := httptest.NewServer(http.HandlerFunc(capd.handler))
	t.Cleanup(ntfy.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- Follow(ctx, Options{
			StageURL: srv.URL,
			StreamID: created.ID,
			Every:    time.Hour,
			Pub:      &Publisher{BaseURL: ntfy.URL, Topic: "stgpatch"},
		})
	}()
	capd.wait(t, 1)
	if _, err := st.Append(created.ID, []byte("tail\n")); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPatch, srv.URL+"/api/v1/streams/"+created.ID, strings.NewReader(`{"exit_code":0}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("patch %d", res.StatusCode)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("follow kept running after the log was patched closed")
	}
	got := capd.wait(t, 2)
	if string(got[1]) != "tail\n[exited 0]\n" {
		t.Fatalf("final batch %q", got[1])
	}
}

func TestFollowFinishedLogPublishesOnce(t *testing.T) {
	st := store.New()
	created, err := st.Create(store.CreateRequest{Title: "build", Kind: store.KindLog})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(created.ID, []byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Close(created.ID, 2); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(st, nil).Handler())
	t.Cleanup(srv.Close)

	capd := &capture{}
	ntfy := httptest.NewServer(http.HandlerFunc(capd.handler))
	t.Cleanup(ntfy.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := Follow(ctx, Options{
		StageURL: srv.URL,
		StreamID: created.ID,
		Every:    time.Hour,
		Pub:      &Publisher{BaseURL: ntfy.URL, Topic: "stgdone"},
	}); err != nil {
		t.Fatal(err)
	}
	got := capd.wait(t, 1)
	if string(got[0]) != "hello\n[exited 2]\n" {
		t.Fatalf("snapshot %q", got[0])
	}
	if capd.calls.Load() != 1 {
		t.Fatalf("calls=%d", capd.calls.Load())
	}
}

func TestFollowEncryptsFinishedLog(t *testing.T) {
	st := store.New()
	created, err := st.Create(store.CreateRequest{Title: "build", Kind: store.KindLog})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(created.ID, []byte("secret-line\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Close(created.ID, 0); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(st, nil).Handler())
	t.Cleanup(srv.Close)

	capd := &capture{}
	ntfy := httptest.NewServer(http.HandlerFunc(capd.handler))
	t.Cleanup(ntfy.Close)

	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	pub := &Publisher{BaseURL: ntfy.URL, Topic: "stgsecret", Key: key}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var link string
	if err := Follow(ctx, Options{
		StageURL:   srv.URL,
		StreamID:   created.ID,
		Every:      time.Hour,
		ViewerPage: "https://litter.catbox.moe/a.html",
		Pub:        pub,
		OnReady:    func(info Ready) { link = info.URL },
	}); err != nil {
		t.Fatal(err)
	}
	got := capd.wait(t, 1)
	if bytes.Contains(got[0], []byte("secret-line")) || bytes.Contains(got[0], []byte("build")) {
		t.Fatalf("plaintext published: %s", got[0])
	}
	env, err := Open(key, "stgsecret", got[0])
	if err != nil {
		t.Fatal(err)
	}
	if env.Body != "secret-line\n[exited 0]\n" || env.Title != "build" {
		t.Fatalf("env %+v", env)
	}
	if !strings.Contains(link, "#") || strings.Contains(strings.Split(link, "#")[0], "k=") {
		t.Fatalf("link %s", link)
	}
	capd.mu.Lock()
	title := capd.titles[0]
	capd.mu.Unlock()
	if title != "" {
		t.Fatalf("title header leaked: %q", title)
	}
}

func TestPublishRejectsEmptyAndBadTopic(t *testing.T) {
	p := &Publisher{BaseURL: "http://127.0.0.1", Topic: "bad topic"}
	if err := p.Publish(context.Background(), Out{Body: []byte("x")}); err == nil {
		t.Fatal("expected topic error")
	}
	p.Topic = "ok"
	if err := p.Publish(context.Background(), Out{}); err == nil {
		t.Fatal("expected empty body error")
	}
	if _, err := NewTopic(); err != nil {
		t.Fatal(err)
	}
}
