package gcs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const apiRoot = "https://storage.googleapis.com"

var (
	ErrNotFound     = errors.New("gcs: object not found")
	ErrPrecondition = errors.New("gcs: precondition failed")
)

// Object is one bucket object. List leaves Body empty.
type Object struct {
	Name       string
	Generation int64
	Body       []byte
}

// Bucket is the small slice of GCS this process uses.
type Bucket interface {
	Get(ctx context.Context, name string) (Object, error)
	Put(ctx context.Context, name string, body []byte, ifGenerationMatch *int64) (Object, error)
	List(ctx context.Context, prefix string) ([]Object, error)
	Delete(ctx context.Context, name string) error
}

// Client talks to the JSON API with a metadata-server token, or Token when set.
type Client struct {
	Name  string
	HTTP  *http.Client
	Root  string
	Token func(context.Context) (string, error)
}

func New(bucket string) *Client {
	return &Client{
		Name:  bucket,
		Token: metadataToken,
	}
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (c *Client) root() string {
	if c.Root != "" {
		return strings.TrimRight(c.Root, "/")
	}
	return apiRoot
}

func (c *Client) Get(ctx context.Context, name string) (Object, error) {
	u := c.root() + "/storage/v1/b/" + url.PathEscape(c.Name) + "/o/" + encodeName(name) + "?alt=media"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Object{}, err
	}
	res, err := c.do(ctx, req)
	if err != nil {
		return Object{}, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return Object{}, ErrNotFound
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return Object{}, err
	}
	if res.StatusCode >= 300 {
		return Object{}, errors.New("gcs get: " + res.Status)
	}
	gen, _ := strconv.ParseInt(res.Header.Get("X-Goog-Generation"), 10, 64)
	return Object{Name: name, Generation: gen, Body: body}, nil
}

func (c *Client) Put(ctx context.Context, name string, body []byte, ifGenerationMatch *int64) (Object, error) {
	q := url.Values{}
	q.Set("uploadType", "media")
	q.Set("name", name)
	if ifGenerationMatch != nil {
		q.Set("ifGenerationMatch", strconv.FormatInt(*ifGenerationMatch, 10))
	}
	u := c.root() + "/upload/storage/v1/b/" + url.PathEscape(c.Name) + "/o?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return Object{}, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := c.do(ctx, req)
	if err != nil {
		return Object{}, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode == http.StatusPreconditionFailed {
		return Object{}, ErrPrecondition
	}
	if res.StatusCode >= 300 {
		return Object{}, errors.New("gcs put: " + res.Status + " " + strings.TrimSpace(string(raw)))
	}
	var wrap struct {
		Generation string `json:"generation"`
	}
	_ = json.Unmarshal(raw, &wrap)
	gen, _ := strconv.ParseInt(wrap.Generation, 10, 64)
	return Object{Name: name, Generation: gen, Body: append([]byte(nil), body...)}, nil
}

func (c *Client) List(ctx context.Context, prefix string) ([]Object, error) {
	var out []Object
	page := ""
	for {
		q := url.Values{}
		q.Set("prefix", prefix)
		if page != "" {
			q.Set("pageToken", page)
		}
		u := c.root() + "/storage/v1/b/" + url.PathEscape(c.Name) + "/o?" + q.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		res, err := c.do(ctx, req)
		if err != nil {
			return nil, err
		}
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		res.Body.Close()
		if res.StatusCode >= 300 {
			return nil, errors.New("gcs list: " + res.Status + " " + strings.TrimSpace(string(raw)))
		}
		var wrap struct {
			Items []struct {
				Name       string `json:"name"`
				Generation string `json:"generation"`
			} `json:"items"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(raw, &wrap); err != nil {
			return nil, err
		}
		for _, it := range wrap.Items {
			gen, _ := strconv.ParseInt(it.Generation, 10, 64)
			out = append(out, Object{Name: it.Name, Generation: gen})
		}
		if wrap.NextPageToken == "" {
			return out, nil
		}
		page = wrap.NextPageToken
	}
}

func (c *Client) Delete(ctx context.Context, name string) error {
	u := c.root() + "/storage/v1/b/" + url.PathEscape(c.Name) + "/o/" + encodeName(name)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	res, err := c.do(ctx, req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if res.StatusCode >= 300 {
		return errors.New("gcs delete: " + res.Status)
	}
	return nil
}

func (c *Client) do(ctx context.Context, req *http.Request) (*http.Response, error) {
	tok := c.Token
	if tok == nil {
		tok = metadataToken
	}
	token, err := tok(ctx)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return c.http().Do(req)
}

func encodeName(name string) string {
	return strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
}

type tokenResp struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

var (
	metaMu = newTokenCache()
)

func metadataToken(ctx context.Context) (string, error) {
	return metaMu.get(ctx)
}
