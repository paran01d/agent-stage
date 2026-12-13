package drive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/paran01d/agent-stage/internal/config"
)

const (
	scope        = "https://www.googleapis.com/auth/drive.file"
	folderName   = "agent-stage"
	folderMime   = "application/vnd.google-apps.folder"
	defaultAPI   = "https://www.googleapis.com"
	defaultAuth  = "https://oauth2.googleapis.com"
	fileFields   = "id,name,mimeType,size,webViewLink,appProperties,createdTime"
	maxListPages = 20
	propLimit    = 120
)

var (
	ErrNotLinked = errors.New("google drive is not linked")
	ErrNotFound  = errors.New("drive file not found")
)

// Status is safe to send to the browser. It has no token.
type Status struct {
	Linked   bool   `json:"linked"`
	Email    string `json:"email,omitempty"`
	FolderID string `json:"folder_id,omitempty"`
}

// Upload is one stream body and the Drive metadata for it.
type Upload struct {
	Name  string
	MIME  string
	Body  []byte
	Props map[string]string
}

// File is a Drive file this app created.
type File struct {
	ID          string
	Name        string
	MIME        string
	Size        int
	WebViewLink string
	Props       map[string]string
	Created     time.Time
}

// Options builds a client. API overrides both the Drive host and the token host.
type Options struct {
	ClientID string
	Secret   string
	API      string
	Load     func() (config.GoogleFile, error)
	Store    func(config.GoogleFile) error
	HTTP     *http.Client
}

// Client talks to Drive and the OAuth token endpoint with net/http.
type Client struct {
	ClientID string
	Secret   string
	API      string
	Upload   string
	Auth     string
	Load     func() (config.GoogleFile, error)
	Store    func(config.GoogleFile) error
	HTTP     *http.Client

	mu      sync.Mutex
	access  string
	refresh string
	expiry  time.Time
}

func New(opt Options) *Client {
	api := defaultAPI
	auth := defaultAuth
	if opt.API != "" {
		api = strings.TrimRight(opt.API, "/")
		auth = api
	} else if v := strings.TrimRight(os.Getenv("STAGE_DRIVE_API"), "/"); v != "" {
		api = v
		auth = api
	}
	httpClient := opt.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 2 * time.Minute}
	}
	return &Client{
		ClientID: opt.ClientID,
		Secret:   opt.Secret,
		API:      api + "/drive/v3",
		Upload:   api + "/upload/drive/v3",
		Auth:     auth,
		Load:     opt.Load,
		Store:    opt.Store,
		HTTP:     httpClient,
	}
}

func (c *Client) Status(context.Context) (Status, error) {
	cfg, err := c.load()
	if errors.Is(err, ErrNotLinked) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, err
	}
	return Status{Linked: true, Email: cfg.Email, FolderID: cfg.FolderID}, nil
}

// AuthURL is the consent page for a loopback login.
func AuthURL(clientID, redirectURI, state, challenge string) string {
	q := url.Values{}
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", scope)
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	return "https://accounts.google.com/o/oauth2/v2/auth?" + q.Encode()
}

// Challenge is the S256 PKCE challenge for a verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Link exchanges a code, creates the agent-stage folder, and returns the file to store.
func (c *Client) Link(ctx context.Context, code, redirectURI, verifier string) (config.GoogleFile, error) {
	tok, err := c.exchange(ctx, code, redirectURI, verifier)
	if err != nil {
		return config.GoogleFile{}, err
	}
	if tok.Refresh == "" {
		return config.GoogleFile{}, errors.New("google did not return a refresh token")
	}
	email, err := c.about(ctx, tok.Access)
	if err != nil {
		return config.GoogleFile{}, err
	}
	folder, err := c.findOrCreateFolder(ctx, tok.Access)
	if err != nil {
		return config.GoogleFile{}, err
	}
	return config.GoogleFile{RefreshToken: tok.Refresh, FolderID: folder, Email: email}, nil
}

func (c *Client) Create(ctx context.Context, up Upload) (File, error) {
	folder, err := c.ensureFolder(ctx)
	if err != nil {
		return File{}, err
	}
	access, err := c.token(ctx)
	if err != nil {
		return File{}, err
	}
	return c.resumable(ctx, access, http.MethodPost, c.Upload+"/files?uploadType=resumable&fields="+url.QueryEscape(fileFields), up, folder)
}

func (c *Client) Update(ctx context.Context, fileID string, up Upload) (File, error) {
	if _, err := c.load(); err != nil {
		return File{}, err
	}
	access, err := c.token(ctx)
	if err != nil {
		return File{}, err
	}
	u := c.Upload + "/files/" + url.PathEscape(fileID) + "?uploadType=resumable&fields=" + url.QueryEscape(fileFields)
	return c.resumable(ctx, access, http.MethodPatch, u, up, "")
}

func (c *Client) List(ctx context.Context, folderID string) ([]File, error) {
	if !safeDriveID(folderID) {
		return nil, errors.New("drive folder id is empty")
	}
	access, err := c.token(ctx)
	if err != nil {
		return nil, err
	}
	var all []File
	page := ""
	q := "'" + folderID + "' in parents and trashed = false"
	for n := 0; n < maxListPages; n++ {
		v := url.Values{}
		v.Set("q", q)
		v.Set("fields", "nextPageToken,files("+fileFields+")")
		v.Set("pageSize", "100")
		v.Set("spaces", "drive")
		if page != "" {
			v.Set("pageToken", page)
		}
		var resp listResponse
		if err := c.getJSON(ctx, access, c.API+"/files?"+v.Encode(), &resp); err != nil {
			return nil, err
		}
		for _, raw := range resp.Files {
			all = append(all, raw.file())
		}
		if resp.Next == "" {
			break
		}
		page = resp.Next
	}
	return all, nil
}

func (c *Client) Download(ctx context.Context, fileID string) ([]byte, string, error) {
	access, err := c.token(ctx)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.API+"/files/"+url.PathEscape(fileID)+"?alt=media", nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, "", ErrNotFound
	}
	if res.StatusCode >= 300 {
		return nil, "", apiErr("download", res)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 32<<20+1))
	if err != nil {
		return nil, "", err
	}
	return body, res.Header.Get("Content-Type"), nil
}

func (c *Client) Trash(ctx context.Context, fileID string) error {
	access, err := c.token(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, c.API+"/files/"+url.PathEscape(fileID), strings.NewReader(`{"trashed":true}`))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if res.StatusCode >= 300 {
		return apiErr("trash", res)
	}
	return nil
}

type tokenResponse struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
}

func (c *Client) exchange(ctx context.Context, code, redirectURI, verifier string) (tokenResponse, error) {
	form := url.Values{}
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.Secret)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("grant_type", "authorization_code")
	form.Set("code_verifier", verifier)
	return c.postToken(ctx, form)
}

func (c *Client) token(ctx context.Context) (string, error) {
	cfg, err := c.load()
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	if c.access != "" && c.refresh == cfg.RefreshToken && time.Now().Before(c.expiry.Add(-30*time.Second)) {
		tok := c.access
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()
	if c.ClientID == "" || c.Secret == "" {
		return "", errors.New("google client id is not configured")
	}
	form := url.Values{}
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.Secret)
	form.Set("refresh_token", cfg.RefreshToken)
	form.Set("grant_type", "refresh_token")
	tok, err := c.postToken(ctx, form)
	if err != nil {
		return "", err
	}
	if tok.Access == "" {
		return "", errors.New("google token response had no access token")
	}
	exp := time.Duration(tok.Expires) * time.Second
	if exp <= 0 {
		exp = time.Hour
	}
	c.mu.Lock()
	c.access = tok.Access
	c.refresh = cfg.RefreshToken
	c.expiry = time.Now().Add(exp)
	c.mu.Unlock()
	return tok.Access, nil
}

func (c *Client) postToken(ctx context.Context, form url.Values) (tokenResponse, error) {
	if c.ClientID == "" || c.Secret == "" {
		return tokenResponse{}, errors.New("google client id is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Auth+"/token", strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return tokenResponse{}, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return tokenResponse{}, err
	}
	if res.StatusCode >= 300 {
		return tokenResponse{}, fmt.Errorf("google token: %s %s", res.Status, strings.TrimSpace(string(raw)))
	}
	var tok tokenResponse
	if err := json.Unmarshal(raw, &tok); err != nil {
		return tokenResponse{}, err
	}
	return tok, nil
}

func (c *Client) about(ctx context.Context, access string) (string, error) {
	var resp struct {
		User struct {
			Email string `json:"emailAddress"`
		} `json:"user"`
	}
	if err := c.getJSON(ctx, access, c.API+"/about?fields="+url.QueryEscape("user(emailAddress)"), &resp); err != nil {
		return "", err
	}
	return resp.User.Email, nil
}

func (c *Client) ensureFolder(ctx context.Context) (string, error) {
	cfg, err := c.load()
	if err != nil {
		return "", err
	}
	if cfg.FolderID != "" {
		return cfg.FolderID, nil
	}
	access, err := c.token(ctx)
	if err != nil {
		return "", err
	}
	id, err := c.findOrCreateFolder(ctx, access)
	if err != nil {
		return "", err
	}
	cfg.FolderID = id
	if c.Store != nil {
		if err := c.Store(cfg); err != nil {
			return "", err
		}
	}
	return id, nil
}

func (c *Client) findOrCreateFolder(ctx context.Context, access string) (string, error) {
	q := "name = 'agent-stage' and mimeType = '" + folderMime + "' and trashed = false"
	v := url.Values{}
	v.Set("q", q)
	v.Set("fields", "files(id)")
	v.Set("pageSize", "10")
	v.Set("spaces", "drive")
	var resp struct {
		Files []struct {
			ID string `json:"id"`
		} `json:"files"`
	}
	if err := c.getJSON(ctx, access, c.API+"/files?"+v.Encode(), &resp); err != nil {
		return "", err
	}
	if len(resp.Files) > 0 && resp.Files[0].ID != "" {
		return resp.Files[0].ID, nil
	}
	body, err := json.Marshal(map[string]string{"name": folderName, "mimeType": folderMime})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.API+"/files", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return "", apiErr("folder", res)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(res.Body).Decode(&created); err != nil {
		return "", err
	}
	if created.ID == "" {
		return "", errors.New("drive folder response had no id")
	}
	return created.ID, nil
}

func (c *Client) resumable(ctx context.Context, access, method, start string, up Upload, parent string) (File, error) {
	mime := up.MIME
	if mime == "" {
		mime = "application/octet-stream"
	}
	meta := map[string]any{
		"name":          up.Name,
		"mimeType":      mime,
		"appProperties": clipProps(up.Props),
	}
	if parent != "" {
		meta["parents"] = []string{parent}
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return File{}, err
	}
	req, err := http.NewRequestWithContext(ctx, method, start, bytes.NewReader(raw))
	if err != nil {
		return File{}, err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("X-Upload-Content-Type", mime)
	req.Header.Set("X-Upload-Content-Length", strconv.Itoa(len(up.Body)))
	res, err := c.HTTP.Do(req)
	if err != nil {
		return File{}, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		io.Copy(io.Discard, res.Body)
		return File{}, ErrNotFound
	}
	if res.StatusCode >= 300 {
		return File{}, apiErr("upload", res)
	}
	loc := res.Header.Get("Location")
	if loc == "" {
		return File{}, errors.New("drive upload did not return a session")
	}
	if rel, err := url.Parse(loc); err == nil && rel.Host == "" {
		base, _ := url.Parse(start)
		loc = base.ResolveReference(rel).String()
	}
	io.Copy(io.Discard, res.Body)

	put, err := http.NewRequestWithContext(ctx, http.MethodPut, loc, bytes.NewReader(up.Body))
	if err != nil {
		return File{}, err
	}
	put.Header.Set("Content-Type", mime)
	put.ContentLength = int64(len(up.Body))
	done, err := c.HTTP.Do(put)
	if err != nil {
		return File{}, err
	}
	defer done.Body.Close()
	if done.StatusCode == http.StatusNotFound {
		return File{}, ErrNotFound
	}
	if done.StatusCode >= 300 {
		return File{}, apiErr("upload", done)
	}
	var got fileJSON
	if err := json.NewDecoder(done.Body).Decode(&got); err != nil {
		return File{}, err
	}
	if got.ID == "" {
		return File{}, errors.New("drive upload response had no id")
	}
	return got.file(), nil
}

func (c *Client) getJSON(ctx context.Context, access, rawURL string, dest any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if res.StatusCode >= 300 {
		return apiErr("list", res)
	}
	return json.NewDecoder(res.Body).Decode(dest)
}

func (c *Client) load() (config.GoogleFile, error) {
	if c.Load == nil {
		return config.GoogleFile{}, ErrNotLinked
	}
	cfg, err := c.Load()
	if err != nil {
		if os.IsNotExist(err) {
			return config.GoogleFile{}, ErrNotLinked
		}
		return config.GoogleFile{}, err
	}
	if cfg.RefreshToken == "" {
		return config.GoogleFile{}, ErrNotLinked
	}
	return cfg, nil
}

type listResponse struct {
	Next  string     `json:"nextPageToken"`
	Files []fileJSON `json:"files"`
}

type fileJSON struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Mime    string            `json:"mimeType"`
	Size    string            `json:"size"`
	Link    string            `json:"webViewLink"`
	Created string            `json:"createdTime"`
	Props   map[string]string `json:"appProperties"`
}

func (f fileJSON) file() File {
	n, _ := strconv.Atoi(f.Size)
	var created time.Time
	if f.Created != "" {
		created, _ = time.Parse(time.RFC3339, f.Created)
	}
	props := map[string]string{}
	for k, v := range f.Props {
		props[k] = v
	}
	return File{
		ID:          f.ID,
		Name:        f.Name,
		MIME:        f.Mime,
		Size:        n,
		WebViewLink: f.Link,
		Props:       props,
		Created:     created,
	}
}

func clipProps(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if len(v) > propLimit {
			v = v[:propLimit]
		}
		out[k] = v
	}
	return out
}

func safeDriveID(id string) bool {
	if id == "" || len(id) > 200 {
		return false
	}
	for _, r := range id {
		if r == '\'' || r == '\\' || r < 32 {
			return false
		}
	}
	return true
}

func apiErr(action string, res *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	return fmt.Errorf("drive %s: %s %s", action, res.Status, strings.TrimSpace(string(raw)))
}
