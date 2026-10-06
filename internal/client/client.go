package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/paran01d/agent-stage/internal/store"
)

type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func New(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTP:    &http.Client{Timeout: 10 * time.Second},
	}
}

type Health struct {
	OK  bool `json:"ok"`
	PID int  `json:"pid"`
}

func (c *Client) Health(ctx context.Context) (*Health, error) {
	var h Health
	if err := c.do(ctx, http.MethodGet, "/api/v1/health", nil, "", &h); err != nil {
		return nil, err
	}
	return &h, nil
}

func (c *Client) Create(ctx context.Context, req store.CreateRequest) (*store.Stream, error) {
	var st store.Stream
	if err := c.do(ctx, http.MethodPost, "/api/v1/streams", req, "application/json", &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (c *Client) List(ctx context.Context) ([]store.Stream, error) {
	var wrap struct {
		Streams []store.Stream `json:"streams"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/streams", nil, "", &wrap); err != nil {
		return nil, err
	}
	return wrap.Streams, nil
}

func (c *Client) Get(ctx context.Context, id string) (*store.Stream, error) {
	var st store.Stream
	if err := c.do(ctx, http.MethodGet, "/api/v1/streams/"+id, nil, "", &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (c *Client) Content(ctx context.Context, id string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/v1/streams/"+id+"/content", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return nil, fmt.Errorf("GET /api/v1/streams/%s/content: %s", id, formatErr(res.StatusCode, raw))
	}
	return io.ReadAll(io.LimitReader(res.Body, 16<<20))
}

func (c *Client) Append(ctx context.Context, id string, data []byte) (*store.Stream, error) {
	var st store.Stream
	if err := c.doRaw(ctx, http.MethodPost, "/api/v1/streams/"+id+"/append", data, "text/plain; charset=utf-8", &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (c *Client) SetContent(ctx context.Context, id string, data []byte, contentType string) (*store.Stream, error) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	var st store.Stream
	if err := c.doRaw(ctx, http.MethodPut, "/api/v1/streams/"+id+"/content", data, contentType, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (c *Client) CloseStream(ctx context.Context, id string, exitCode int) (*store.Stream, error) {
	var st store.Stream
	if err := c.do(ctx, http.MethodPatch, "/api/v1/streams/"+id, map[string]any{
		"exit_code": exitCode,
	}, "application/json", &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (c *Client) SetSessionTitle(ctx context.Context, sessionID, title string) (int, error) {
	var wrap struct {
		Updated int `json:"updated"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v1/session", map[string]string{
		"session_id": sessionID,
		"title":      title,
	}, "application/json", &wrap); err != nil {
		return 0, err
	}
	return wrap.Updated, nil
}

func (c *Client) Focus(ctx context.Context, streamID, sessionID string) (int, error) {
	var wrap struct {
		Viewers int `json:"viewers"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v1/focus", map[string]string{
		"stream_id":  streamID,
		"session_id": sessionID,
	}, "application/json", &wrap); err != nil {
		return 0, err
	}
	return wrap.Viewers, nil
}

type ShareInfo struct {
	URL  string `json:"url"`
	Live bool   `json:"live"`
}

func (c *Client) Share(ctx context.Context, id string, body any) (*ShareInfo, error) {
	var info ShareInfo
	if err := c.do(ctx, http.MethodPost, "/api/v1/streams/"+id+"/share", body, "application/json", &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func (c *Client) Delete(ctx context.Context, id string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.BaseURL+"/api/v1/streams/"+id, nil)
	if err != nil {
		return err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNoContent || res.StatusCode == http.StatusOK {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	return fmt.Errorf("delete %s: %s", res.Status, bytes.TrimSpace(body))
}

func (c *Client) do(ctx context.Context, method, path string, payload any, contentType string, dest any) error {
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	if contentType == "" && payload != nil {
		contentType = "application/json"
	}
	return c.doRaw(ctx, method, path, body, contentType, dest)
}

func (c *Client) doRaw(ctx context.Context, method, path string, body []byte, contentType string, dest any) error {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxRead))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s", method, path, formatErr(res.StatusCode, raw))
	}
	if dest == nil || res.StatusCode == http.StatusNoContent || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

func formatErr(status int, raw []byte) string {
	var wrap struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &wrap) == nil && wrap.Error != "" {
		return fmt.Sprintf("%d %s", status, wrap.Error)
	}
	return fmt.Sprintf("%d %s", status, bytes.TrimSpace(raw))
}

const maxRead = 1 << 20
