package share

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/paran01d/agent-stage/internal/config"
)

const litterboxEndpoint = "https://litterbox.catbox.moe/resources/internals/api.php"

// ViewerTTL is how long a published copy of the decrypting page is reused.
// Litterbox keeps a 72h upload; this stops short of that so a cached URL is
// not handed out after the file is gone.
const ViewerTTL = 60 * time.Hour

type viewerCache struct {
	URL     string    `json:"url"`
	Expires time.Time `json:"expires"`
	SHA     string    `json:"sha"`
}

// EnsurePublicViewer returns a URL that serves shareHTML. A cached upload is
// reused while it still answers and matches this HTML. The page contains no
// stream contents and no key.
func EnsurePublicViewer(ctx context.Context, shareHTML []byte) (string, error) {
	return ensurePublicViewer(ctx, shareHTML, filepath.Join(config.Home(), "share-viewer.json"), litterboxEndpoint, nil)
}

func ensurePublicViewer(ctx context.Context, shareHTML []byte, cachePath, endpoint string, client *http.Client) (string, error) {
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	sum := sha256.Sum256(shareHTML)
	want := hex.EncodeToString(sum[:])
	if page, ok := readViewerCache(cachePath, want, endpoint); ok && viewerAlive(ctx, client, page) {
		return page, nil
	}
	page, err := uploadViewer(ctx, client, endpoint, shareHTML)
	if err != nil {
		return "", err
	}
	_ = writeViewerCache(cachePath, viewerCache{
		URL:     page,
		Expires: time.Now().Add(ViewerTTL),
		SHA:     want,
	})
	return page, nil
}

func readViewerCache(path, wantSHA, endpoint string) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var cached viewerCache
	if json.Unmarshal(raw, &cached) != nil || cached.URL == "" || cached.SHA != wantSHA {
		return "", false
	}
	if time.Now().After(cached.Expires) {
		return "", false
	}
	if err := acceptViewer(endpoint, cached.URL); err != nil {
		return "", false
	}
	return cached.URL, true
}

func writeViewerCache(path string, cached viewerCache) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(cached)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

func viewerAlive(ctx context.Context, client *http.Client, page string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, page, nil)
	if err != nil {
		return false
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	return res.StatusCode == http.StatusOK
}

func uploadViewer(ctx context.Context, client *http.Client, endpoint string, shareHTML []byte) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("reqtype", "fileupload"); err != nil {
		return "", err
	}
	if err := w.WriteField("time", "72h"); err != nil {
		return "", err
	}
	part, err := w.CreateFormFile("fileToUpload", "share.html")
	if err != nil {
		return "", err
	}
	if _, err := part.Write(shareHTML); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
	if res.StatusCode >= 300 {
		return "", fmt.Errorf("viewer upload %s: %s", res.Status, bytes.TrimSpace(raw))
	}
	page := strings.TrimSpace(string(raw))
	if err := acceptViewer(endpoint, page); err != nil {
		return "", err
	}
	return page, nil
}

func acceptViewer(endpoint, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Fragment != "" {
		return fmt.Errorf("refusing viewer URL %q", raw)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("refusing viewer URL %q", raw)
	}
	if endpoint != litterboxEndpoint {
		return nil
	}
	if u.Scheme != "https" {
		return fmt.Errorf("refusing viewer URL %q", raw)
	}
	switch u.Host {
	case "litter.catbox.moe", "files.catbox.moe":
		return nil
	default:
		return fmt.Errorf("refusing viewer host %q", u.Host)
	}
}
