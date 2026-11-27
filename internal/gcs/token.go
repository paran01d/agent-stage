package gcs

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

type tokenCache struct {
	mu     sync.Mutex
	token  string
	expiry time.Time
	now    func() time.Time
	fetch  func(context.Context) (string, time.Time, error)
}

func newTokenCache() *tokenCache {
	return &tokenCache{
		now:   time.Now,
		fetch: fetchMetadataToken,
	}
}

func (c *tokenCache) get(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.now().Before(c.expiry) {
		return c.token, nil
	}
	tok, exp, err := c.fetch(ctx)
	if err != nil {
		return "", err
	}
	c.token = tok
	c.expiry = exp
	return tok, nil
}

func fetchMetadataToken(ctx context.Context) (string, time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token", nil)
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return "", time.Time{}, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", time.Time{}, err
	}
	if res.StatusCode >= 300 {
		return "", time.Time{}, errStatus(res.Status)
	}
	var wrap tokenResp
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return "", time.Time{}, err
	}
	if wrap.AccessToken == "" {
		return "", time.Time{}, errStatus("metadata token was empty")
	}
	ttl := time.Duration(wrap.ExpiresIn) * time.Second
	if ttl > time.Minute {
		ttl -= time.Minute
	}
	return wrap.AccessToken, time.Now().Add(ttl), nil
}

type statusErr string

func (e statusErr) Error() string { return string(e) }

func errStatus(s string) error { return statusErr("gcs metadata: " + s) }
