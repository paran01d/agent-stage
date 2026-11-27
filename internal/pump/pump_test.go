package pump

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/paran01d/agent-stage/internal/client"
	"github.com/paran01d/agent-stage/internal/cloudlink"
	"github.com/paran01d/agent-stage/internal/server"
	"github.com/paran01d/agent-stage/internal/share"
	"github.com/paran01d/agent-stage/internal/store"
)

func TestPumpBackfillAppendAndConflict(t *testing.T) {
	ctx := context.Background()
	cloudStore := store.New()
	srv := server.New(cloudStore, nil)
	srv.Token = "tok"
	srv.PublicURL = "https://stage.example"
	srv.Shares = share.NewBook("")
	var creates atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/streams" {
			if creates.Add(1) == 1 {
				http.Error(w, "starting", http.StatusServiceUnavailable)
				return
			}
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)

	local := store.New()
	st, err := local.Create(store.CreateRequest{
		ID:           "s_build",
		Title:        "build",
		Kind:         store.KindLog,
		SessionID:    "sess",
		SessionTitle: "Work",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := local.Append(st.ID, []byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Append(st.ID, []byte("two\n")); err != nil {
		t.Fatal(err)
	}

	ctrl := NewController(local)
	ctrl.Configure(ctx, cloudlink.Link{URL: ts.URL, Token: "tok", Machine: "laptop-aa"})
	t.Cleanup(ctrl.Stop)

	remote := client.New(ts.URL)
	remote.Token = "tok"
	waitFor(t, func() bool {
		body, err := remote.Content(ctx, st.ID)
		return err == nil && string(body) == "one\ntwo\n"
	})
	got, err := remote.Get(ctx, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Meta["machine"] != "laptop-aa" || got.SessionTitle != "Work" {
		t.Fatalf("meta %+v title %q", got.Meta, got.SessionTitle)
	}

	if _, err := local.Append(st.ID, []byte("three\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		body, err := remote.Content(ctx, st.ID)
		return err == nil && string(body) == "one\ntwo\nthree\n"
	})

	// A stream that already exists is updated, not treated as a hard failure.
	other := store.New()
	if _, err := other.Create(store.CreateRequest{ID: "s_build", Title: "old", Kind: store.KindLog}); err != nil {
		t.Fatal(err)
	}
	clashSrv := server.New(other, nil)
	clashSrv.Token = "tok"
	clashSrv.Shares = share.NewBook("")
	clash := httptest.NewServer(clashSrv.Handler())
	t.Cleanup(clash.Close)
	ctrl.Configure(ctx, cloudlink.Link{URL: clash.URL, Token: "tok", Machine: "laptop-aa"})
	if err := ctrl.Sync(ctx, st.ID); err != nil {
		t.Fatal(err)
	}
	remote2 := client.New(clash.URL)
	remote2.Token = "tok"
	body, err := remote2.Content(ctx, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "one\ntwo\nthree\n" {
		t.Fatalf("conflict body %q", body)
	}
}

func TestPumpSkipsFocus(t *testing.T) {
	ctx := context.Background()
	cloudStore := store.New()
	srv := server.New(cloudStore, nil)
	srv.Token = "tok"
	srv.Shares = share.NewBook("")
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	local := store.New()
	ctrl := NewController(local)
	ctrl.Configure(ctx, cloudlink.Link{URL: ts.URL, Token: "tok", Machine: "laptop"})
	t.Cleanup(ctrl.Stop)
	local.Focus("missing", "sess")
	if n := len(cloudStore.List()); n != 0 {
		t.Fatalf("focus created %d streams", n)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestShareRequiresLoginMessage(t *testing.T) {
	local := store.New()
	st, err := local.Create(store.CreateRequest{Title: "x", Kind: store.KindText, Status: store.StatusDone})
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewController(local)
	remote := NewRemote(ctrl)
	if _, err := remote.Share(context.Background(), st.ID, ""); err == nil || !strings.Contains(err.Error(), "cloud login") {
		t.Fatalf("got %v", err)
	}
}
