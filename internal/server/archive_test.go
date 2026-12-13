package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/paran01d/agent-stage/internal/archive"
	"github.com/paran01d/agent-stage/internal/drive"
	"github.com/paran01d/agent-stage/internal/store"
)

func TestFilesHiddenOnCloud(t *testing.T) {
	srv := New(store.New(), nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	res, err := http.Get(ts.URL + "/api/v1/files")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("files %d", res.StatusCode)
	}
}

func TestSaveRequiresLink(t *testing.T) {
	srv, ts := archiveServer(t, &memDrive{linked: false})
	st := makeStream(t, ts.URL, store.KindImage, []byte("png"))
	res, err := http.Post(ts.URL+"/api/v1/streams/"+st.ID+"/save", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("status %d", res.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["linked"] != false {
		t.Fatalf("body %v", body)
	}
	if len(srv.Archive.List()) != 0 {
		t.Fatal("index written")
	}
}

func TestSaveUpdateCleanAndDrop(t *testing.T) {
	drv := &memDrive{linked: true, folder: "folder", files: map[string]*memFile{}}
	srv, ts := archiveServer(t, drv)
	st := makeStream(t, ts.URL, store.KindAudio, []byte("one"))
	res := postSave(t, ts.URL, st.ID)
	if res.Kind != "audio" || res.DriveFileID == "" || drv.creates != 1 {
		t.Fatalf("saved %+v creates %d", res, drv.creates)
	}
	putContent(t, ts.URL, st.ID, []byte("two"), "audio/wav")
	again := postSave(t, ts.URL, st.ID)
	if again.DriveFileID != res.DriveFileID || drv.creates != 1 {
		t.Fatalf("second %+v creates %d", again, drv.creates)
	}
	body := getBytes(t, ts.URL+"/api/v1/archive/"+st.ID+"/content")
	if string(body) != "two" {
		t.Fatalf("content %q", body)
	}
	drv.mu.Lock()
	delete(drv.files[again.DriveFileID].file.Props, "title")
	drv.mu.Unlock()
	list, err := http.Get(ts.URL + "/api/v1/archive")
	if err != nil {
		t.Fatal(err)
	}
	defer list.Body.Close()
	var listed struct {
		Items []archive.Record `json:"items"`
	}
	if err := json.NewDecoder(list.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || listed.Items[0].Title != "clip" {
		t.Fatalf("title after reconcile %+v", listed.Items)
	}

	creq, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/clean", bytes.NewReader([]byte(`{"finished":true}`)))
	if err != nil {
		t.Fatal(err)
	}
	creq.Header.Set("Content-Type", "application/json")
	cres, err := http.DefaultClient.Do(creq)
	if err != nil {
		t.Fatal(err)
	}
	cres.Body.Close()
	if cres.StatusCode != http.StatusOK {
		t.Fatalf("clean %d", cres.StatusCode)
	}
	if _, _, ok := srv.Store.Get(st.ID); ok {
		t.Fatal("live stream still present")
	}
	body = getBytes(t, ts.URL+"/api/v1/archive/"+st.ID+"/content")
	if string(body) != "two" {
		t.Fatalf("after clean %q", body)
	}
	if _, ok := srv.Archive.Get(st.ID); !ok {
		t.Fatal("index lost")
	}

	drop, err := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/archive/"+st.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	dropRes, err := http.DefaultClient.Do(drop)
	if err != nil {
		t.Fatal(err)
	}
	dropRes.Body.Close()
	if dropRes.StatusCode != http.StatusNoContent {
		t.Fatalf("drop %d", dropRes.StatusCode)
	}
	miss, err := http.Get(ts.URL + "/api/v1/archive/" + st.ID + "/content")
	if err != nil {
		t.Fatal(err)
	}
	miss.Body.Close()
	if miss.StatusCode != http.StatusNotFound {
		t.Fatalf("content after drop %d", miss.StatusCode)
	}
}

func TestArchiveReconcile(t *testing.T) {
	drv := &memDrive{linked: true, folder: "folder", files: map[string]*memFile{}}
	srv, ts := archiveServer(t, drv)
	if err := srv.Archive.Put(archive.Record{
		StreamID: "s_gone", DriveFileID: "missing", Title: "old", Kind: "image", SavedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	drv.files["file-remote"] = &memFile{file: drive.File{
		ID: "file-remote", Name: "remote.wav", MIME: "audio/wav", Size: 3,
		WebViewLink: "https://drive.example/remote",
		Props:       map[string]string{"stage_id": "s_remote", "kind": "audio", "content_type": "audio/wav", "title": "remote take"},
	}, body: []byte("wav")}
	res, err := http.Get(ts.URL + "/api/v1/archive")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var wrap struct {
		Items []archive.Record `json:"items"`
	}
	if err := json.NewDecoder(res.Body).Decode(&wrap); err != nil {
		t.Fatal(err)
	}
	if len(wrap.Items) != 1 || wrap.Items[0].StreamID != "s_remote" || wrap.Items[0].Title != "remote take" {
		t.Fatalf("items %+v", wrap.Items)
	}
}

func archiveServer(t *testing.T, drv Drive) (*Server, *httptest.Server) {
	t.Helper()
	book := archive.NewBook(filepath.Join(t.TempDir(), "archive.json"))
	if err := book.Load(); err != nil {
		t.Fatal(err)
	}
	srv := New(store.New(), nil)
	srv.Archive = book
	srv.Drive = drv
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func makeStream(t *testing.T, base string, kind store.Kind, body []byte) store.Stream {
	t.Helper()
	res, err := http.Post(base+"/api/v1/streams", "application/json", bytes.NewReader([]byte(`{"title":"clip","kind":"`+string(kind)+`"}`)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create %d", res.StatusCode)
	}
	var st store.Stream
	if err := json.NewDecoder(res.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	putContent(t, base, st.ID, body, "audio/wav")
	return st
}

func putContent(t *testing.T, base, id string, body []byte, ct string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, base+"/api/v1/streams/"+id+"/content", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", ct)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("put %d %s", res.StatusCode, raw)
	}
}

func postSave(t *testing.T, base, id string) archive.Record {
	t.Helper()
	res, err := http.Post(base+"/api/v1/streams/"+id+"/save", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("save %d %s", res.StatusCode, raw)
	}
	var rec archive.Record
	if err := json.NewDecoder(res.Body).Decode(&rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func getBytes(t *testing.T, rawURL string) []byte {
	t.Helper()
	res, err := http.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("get %s %d", rawURL, res.StatusCode)
	}
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type memDrive struct {
	mu      sync.Mutex
	linked  bool
	folder  string
	files   map[string]*memFile
	creates int
	next    int
}

type memFile struct {
	file drive.File
	body []byte
	gone bool
}

func (m *memDrive) Status(context.Context) (drive.Status, error) {
	return drive.Status{Linked: m.linked, FolderID: m.folder, Email: "a@b.c"}, nil
}

func (m *memDrive) Create(_ context.Context, up drive.Upload) (drive.File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.linked {
		return drive.File{}, drive.ErrNotLinked
	}
	m.creates++
	m.next++
	id := "f" + strconv.Itoa(m.next)
	f := drive.File{
		ID: id, Name: up.Name, MIME: up.MIME, Size: len(up.Body),
		WebViewLink: "https://drive.example/" + id, Props: up.Props,
	}
	m.files[id] = &memFile{file: f, body: append([]byte(nil), up.Body...)}
	return f, nil
}

func (m *memDrive) Update(_ context.Context, fileID string, up drive.Upload) (drive.File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.files[fileID]
	if st == nil || st.gone {
		return drive.File{}, drive.ErrNotFound
	}
	st.body = append([]byte(nil), up.Body...)
	st.file.Name = up.Name
	st.file.MIME = up.MIME
	st.file.Size = len(up.Body)
	st.file.Props = up.Props
	return st.file, nil
}

func (m *memDrive) List(context.Context, string) ([]drive.File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []drive.File
	for _, st := range m.files {
		if st.gone {
			continue
		}
		out = append(out, st.file)
	}
	return out, nil
}

func (m *memDrive) Download(_ context.Context, fileID string) ([]byte, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.files[fileID]
	if st == nil || st.gone {
		return nil, "", drive.ErrNotFound
	}
	return append([]byte(nil), st.body...), st.file.MIME, nil
}

func (m *memDrive) Trash(_ context.Context, fileID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.files[fileID]
	if st == nil {
		return drive.ErrNotFound
	}
	st.gone = true
	return nil
}
