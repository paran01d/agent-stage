package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/paran01d/agent-stage/internal/share"
	"github.com/paran01d/agent-stage/internal/store"
)

func TestAuthAndShareToken(t *testing.T) {
	st := store.New()
	mine, err := st.Create(store.CreateRequest{ID: "s_mine", Title: "mine", Kind: store.KindLog})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(mine.ID, []byte("secret log\n")); err != nil {
		t.Fatal(err)
	}
	other, err := st.Create(store.CreateRequest{ID: "s_other", Title: "other", Kind: store.KindText, Status: store.StatusDone})
	if err != nil {
		t.Fatal(err)
	}

	srv := New(st, nil)
	srv.Token = "agent-token"
	srv.PublicURL = "https://stage.example"
	book := share.NewBook("")
	srv.Shares = book
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	if res := get(t, ts.URL+"/api/v1/streams", ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("open list %d", res.StatusCode)
	}
	if res := get(t, ts.URL+"/api/v1/streams", "Bearer agent-token"); res.StatusCode != http.StatusOK {
		t.Fatalf("bearer list %d", res.StatusCode)
	}

	login, err := http.Post(ts.URL+"/api/v1/login", "application/json", strings.NewReader(`{"token":"nope"}`))
	if err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	if login.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad login %d", login.StatusCode)
	}
	login, err = http.Post(ts.URL+"/api/v1/login", "application/json", strings.NewReader(`{"token":"agent-token"}`))
	if err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	if login.StatusCode != http.StatusOK {
		t.Fatalf("login %d", login.StatusCode)
	}
	var cookie *http.Cookie
	for _, c := range login.Cookies() {
		if c.Name == sessionCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("missing session cookie")
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/streams", nil)
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("cookie list %d", res.StatusCode)
	}

	shareReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/streams/"+mine.ID+"/share", nil)
	shareReq.Header.Set("Authorization", "Bearer agent-token")
	shareRes, err := http.DefaultClient.Do(shareReq)
	if err != nil {
		t.Fatal(err)
	}
	defer shareRes.Body.Close()
	if shareRes.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(shareRes.Body)
		t.Fatalf("share %d %s", shareRes.StatusCode, raw)
	}
	var info struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(shareRes.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(info.URL, "https://stage.example/s/")
	if token == "" || token == info.URL {
		t.Fatalf("url %q", info.URL)
	}

	open := get(t, ts.URL+"/api/v1/shared/"+token, "")
	if open.StatusCode != http.StatusOK {
		t.Fatalf("shared get %d", open.StatusCode)
	}
	var got store.Stream
	if err := json.NewDecoder(open.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	open.Body.Close()
	if got.ID != mine.ID {
		t.Fatalf("shared id %s", got.ID)
	}

	body := get(t, ts.URL+"/api/v1/shared/"+token+"/content", "")
	raw, _ := io.ReadAll(body.Body)
	body.Body.Close()
	if body.StatusCode != http.StatusOK || string(raw) != "secret log\n" {
		t.Fatalf("shared content %d %q", body.StatusCode, raw)
	}

	appendReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/streams/"+mine.ID+"/append", strings.NewReader("x"))
	appendRes, err := http.DefaultClient.Do(appendReq)
	if err != nil {
		t.Fatal(err)
	}
	appendRes.Body.Close()
	if appendRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anon append %d", appendRes.StatusCode)
	}
	otherURL := ts.URL + "/api/v1/streams/" + other.ID
	otherRes := get(t, otherURL, "Bearer "+token)
	if otherRes.StatusCode != http.StatusUnauthorized {
		otherRes.Body.Close()
		t.Fatalf("share token used as bearer %d", otherRes.StatusCode)
	}
	otherRes.Body.Close()

	againReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/streams/"+mine.ID+"/share", nil)
	againReq.Header.Set("Authorization", "Bearer agent-token")
	againRes, err := http.DefaultClient.Do(againReq)
	if err != nil {
		t.Fatal(err)
	}
	defer againRes.Body.Close()
	var again struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(againRes.Body).Decode(&again); err != nil {
		t.Fatal(err)
	}
	if again.URL != info.URL {
		t.Fatalf("second share %q want %q", again.URL, info.URL)
	}
}

func TestNotReady(t *testing.T) {
	srv := New(store.New(), nil)
	srv.WaitReady = true
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	res, err := http.Get(ts.URL + "/api/v1/streams")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("streams while starting %d", res.StatusCode)
	}
	health, err := http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	health.Body.Close()
	if health.StatusCode != http.StatusOK {
		t.Fatalf("health %d", health.StatusCode)
	}
	srv.SetReady(true)
	res, err = http.Get(ts.URL + "/api/v1/streams")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("streams ready %d", res.StatusCode)
	}
}

func get(t *testing.T, url, auth string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
