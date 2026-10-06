package share

import (
	"encoding/base64"
	"net/url"
	"strings"
)

// Link is the page a person opens. The key is in the fragment, which browsers
// do not send when they fetch the page or subscribe to ntfy.
func Link(page string, p *Publisher) string {
	if p == nil || len(p.Key) == 0 {
		if p == nil {
			return ""
		}
		return WebURL(p.BaseURL, p.Topic)
	}
	q := url.Values{}
	q.Set("t", p.Topic)
	q.Set("k", base64.RawURLEncoding.EncodeToString(p.Key))
	base := strings.TrimRight(p.BaseURL, "/")
	if base != "" && base != DefaultServer {
		q.Set("s", base)
	}
	return strings.TrimRight(page, "#") + "#" + q.Encode()
}
