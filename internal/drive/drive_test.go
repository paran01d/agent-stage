package drive

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/paran01d/agent-stage/internal/config"
)

func TestRefreshUploadUpdateListDownloadTrash(t *testing.T) {
	fake := newFakeDrive()
	ts := httptest.NewServer(fake.handler())
	t.Cleanup(ts.Close)

	cfg := config.GoogleFile{RefreshToken: "refresh-1"}
	c := New(Options{
		ClientID: "client",
		Secret:   "secret",
		API:      ts.URL,
		Load:     func() (config.GoogleFile, error) { return cfg, nil },
		Store: func(next config.GoogleFile) error {
			cfg = next
			return nil
		},
	})

	up := Upload{
		Name:  "2026-11-02 pic.png",
		MIME:  "image/png",
		Body:  []byte("png-bytes"),
		Props: map[string]string{"stage_id": "s_pic", "kind": "image"},
	}
	created, err := c.Create(context.Background(), up)
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || cfg.FolderID == "" {
		t.Fatalf("created %+v folder %q", created, cfg.FolderID)
	}
	if created.Props["stage_id"] != "s_pic" {
		t.Fatalf("props %+v", created.Props)
	}
	if fake.refreshes != 1 {
		t.Fatalf("refreshes %d", fake.refreshes)
	}

	up.Body = []byte("png-bytes-2")
	updated, err := c.Update(context.Background(), created.ID, up)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != created.ID {
		t.Fatalf("update id %s", updated.ID)
	}
	body, mime, err := c.Download(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "png-bytes-2" || !strings.Contains(mime, "image/png") {
		t.Fatalf("body %q mime %q", body, mime)
	}
	list, err := c.List(context.Background(), cfg.FolderID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("list %+v", list)
	}
	if err := c.Trash(context.Background(), created.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Download(context.Background(), created.ID); err != ErrNotFound {
		t.Fatalf("download after trash: %v", err)
	}
	list, err = c.List(context.Background(), cfg.FolderID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("trashed still listed: %+v", list)
	}
	if _, err := c.Update(context.Background(), "missing", up); err != ErrNotFound {
		t.Fatalf("missing update: %v", err)
	}
}

func TestLinkAndStatus(t *testing.T) {
	fake := newFakeDrive()
	ts := httptest.NewServer(fake.handler())
	t.Cleanup(ts.Close)
	c := New(Options{ClientID: "client", Secret: "secret", API: ts.URL})
	st, err := c.Status(context.Background())
	if err != nil || st.Linked {
		t.Fatalf("status %+v %v", st, err)
	}
	verifier := "verifier-value-verifier-value-verifier"
	got, err := c.Link(context.Background(), "code-1", "http://127.0.0.1:1/callback", verifier)
	if err != nil {
		t.Fatal(err)
	}
	if got.RefreshToken != "refresh-new" || got.Email != "a@b.c" || got.FolderID == "" {
		t.Fatalf("link %+v", got)
	}
	if fake.lastVerifier != verifier {
		t.Fatalf("verifier %q", fake.lastVerifier)
	}
	auth := AuthURL("client", "http://127.0.0.1:9/callback", "state", Challenge(verifier))
	u, err := url.Parse(auth)
	if err != nil {
		t.Fatal(err)
	}
	if u.Query().Get("code_challenge_method") != "S256" || u.Query().Get("scope") != scope {
		t.Fatalf("auth %s", auth)
	}
}

func TestStatusNotLinked(t *testing.T) {
	c := New(Options{Load: func() (config.GoogleFile, error) {
		return config.GoogleFile{}, os.ErrNotExist
	}})
	st, err := c.Status(context.Background())
	if err != nil || st.Linked {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := c.Create(context.Background(), Upload{Name: "x", Body: []byte("a")}); err != ErrNotLinked {
		t.Fatalf("create: %v", err)
	}
}

type fakeDrive struct {
	mu           sync.Mutex
	files        map[string]*stored
	folder       string
	refreshes    int
	lastVerifier string
	next         int
}

type stored struct {
	meta fileJSON
	body []byte
	gone bool
}

func newFakeDrive() *fakeDrive {
	return &fakeDrive{files: map[string]*stored{}}
}

func (f *fakeDrive) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", f.token)
	mux.HandleFunc("GET /drive/v3/about", f.about)
	mux.HandleFunc("GET /drive/v3/files", f.list)
	mux.HandleFunc("POST /drive/v3/files", f.createFolder)
	mux.HandleFunc("GET /drive/v3/files/{id}", f.download)
	mux.HandleFunc("PATCH /drive/v3/files/{id}", f.trash)
	mux.HandleFunc("POST /upload/drive/v3/files", f.startCreate)
	mux.HandleFunc("PATCH /upload/drive/v3/files/{id}", f.startUpdate)
	mux.HandleFunc("PUT /upload/session/{id}", f.finish)
	return mux
}

func (f *fakeDrive) token(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(raw))
	if form.Get("client_id") != "client" || form.Get("client_secret") != "secret" {
		http.Error(w, "client", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch form.Get("grant_type") {
	case "refresh_token":
		if form.Get("refresh_token") == "" {
			http.Error(w, "refresh", http.StatusBadRequest)
			return
		}
		f.refreshes++
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access", "expires_in": 3600})
	case "authorization_code":
		f.lastVerifier = form.Get("code_verifier")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "access",
			"refresh_token": "refresh-new",
			"expires_in":    3600,
		})
	default:
		http.Error(w, "grant", http.StatusBadRequest)
	}
}

func (f *fakeDrive) about(w http.ResponseWriter, r *http.Request) {
	if !bearer(r) {
		http.Error(w, "auth", http.StatusUnauthorized)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"user": map[string]string{"emailAddress": "a@b.c"}})
}

func (f *fakeDrive) list(w http.ResponseWriter, r *http.Request) {
	if !bearer(r) {
		http.Error(w, "auth", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query().Get("q")
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.Contains(q, folderMime) {
		files := []map[string]string{}
		if f.folder != "" {
			files = append(files, map[string]string{"id": f.folder})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"files": files})
		return
	}
	var files []fileJSON
	for _, st := range f.files {
		if st.gone {
			continue
		}
		files = append(files, st.meta)
	}
	_ = json.NewEncoder(w).Encode(listResponse{Files: files})
}

func (f *fakeDrive) createFolder(w http.ResponseWriter, r *http.Request) {
	if !bearer(r) {
		http.Error(w, "auth", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.folder == "" {
		f.folder = "folder-1"
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"id": f.folder})
}

func (f *fakeDrive) download(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("alt") != "media" {
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	st := f.files[r.PathValue("id")]
	f.mu.Unlock()
	if st == nil || st.gone {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", st.meta.Mime)
	_, _ = w.Write(st.body)
}

func (f *fakeDrive) trash(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.files[r.PathValue("id")]
	if st == nil {
		http.NotFound(w, r)
		return
	}
	st.gone = true
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{}`))
}

func (f *fakeDrive) startCreate(w http.ResponseWriter, r *http.Request) {
	f.start(w, r, "")
}

func (f *fakeDrive) startUpdate(w http.ResponseWriter, r *http.Request) {
	f.start(w, r, r.PathValue("id"))
}

func (f *fakeDrive) start(w http.ResponseWriter, r *http.Request, id string) {
	if !bearer(r) {
		http.Error(w, "auth", http.StatusUnauthorized)
		return
	}
	var meta struct {
		Name    string            `json:"name"`
		Mime    string            `json:"mimeType"`
		Parents []string          `json:"parents"`
		Props   map[string]string `json:"appProperties"`
	}
	if err := json.NewDecoder(r.Body).Decode(&meta); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if id == "" {
		if f.folder == "" {
			f.folder = "folder-1"
		}
		if len(meta.Parents) != 1 || meta.Parents[0] != f.folder {
			http.Error(w, "parent", http.StatusBadRequest)
			return
		}
		f.next++
		id = "file-" + strconv.Itoa(f.next)
		f.files[id] = &stored{}
	}
	st := f.files[id]
	if st == nil || st.gone {
		http.NotFound(w, r)
		return
	}
	st.meta = fileJSON{ID: id, Name: meta.Name, Mime: meta.Mime, Props: meta.Props, Link: "https://drive.example/file/" + id}
	w.Header().Set("Location", "/upload/session/"+id)
	w.WriteHeader(http.StatusOK)
}

func (f *fakeDrive) finish(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.files[r.PathValue("id")]
	if st == nil || st.gone {
		http.NotFound(w, r)
		return
	}
	st.body = append([]byte(nil), body...)
	st.meta.Size = strconv.Itoa(len(body))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st.meta)
}

func bearer(r *http.Request) bool {
	return r.Header.Get("Authorization") == "Bearer access"
}
