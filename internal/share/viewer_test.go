package share

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsurePublicViewerUploadsAndReuses(t *testing.T) {
	var uploads int
	pageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<!doctype html>"))
	}))
	t.Cleanup(pageSrv.Close)

	uploadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uploads++
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		if r.FormValue("time") != "72h" || r.FormValue("reqtype") != "fileupload" {
			t.Errorf("form time=%q req=%q", r.FormValue("time"), r.FormValue("reqtype"))
		}
		fmt.Fprintln(w, pageSrv.URL+"/share.html")
	}))
	t.Cleanup(uploadSrv.Close)

	cache := filepath.Join(t.TempDir(), "share-viewer.json")
	html := []byte("<!doctype html><p>viewer</p>")
	client := pageSrv.Client()
	page, err := ensurePublicViewer(context.Background(), html, cache, uploadSrv.URL, client)
	if err != nil {
		t.Fatal(err)
	}
	if page != pageSrv.URL+"/share.html" {
		t.Fatalf("page %q", page)
	}
	again, err := ensurePublicViewer(context.Background(), html, cache, uploadSrv.URL, client)
	if err != nil {
		t.Fatal(err)
	}
	if again != page || uploads != 1 {
		t.Fatalf("again=%q uploads=%d", again, uploads)
	}
}

func TestLinkKeepsKeyInFragment(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	p := &Publisher{BaseURL: DefaultServer, Topic: "stgabc", Key: key}
	link := Link("https://litter.catbox.moe/a.html", p)
	parts := strings.SplitN(link, "#", 2)
	if len(parts) != 2 || strings.Contains(parts[0], "k=") {
		t.Fatalf("key escaped the fragment: %s", link)
	}
	if !strings.Contains(parts[1], "t=stgabc") || !strings.Contains(parts[1], "k=") {
		t.Fatalf("fragment %s", parts[1])
	}
	if strings.Contains(parts[1], "s=") {
		t.Fatalf("default server should be omitted: %s", parts[1])
	}
}
