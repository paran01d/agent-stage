package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/paran01d/agent-stage/internal/client"
	"github.com/paran01d/agent-stage/internal/daemon"
)

func ensureClient(ctx context.Context) (*client.Client, error) {
	url, err := daemon.Ensure(ctx)
	if err != nil {
		return nil, err
	}
	c := client.New(url)
	if _, err := c.Health(ctx); err != nil {
		return nil, fmt.Errorf("daemon not healthy at %s: %w", url, err)
	}
	return c, nil
}

// viewerBase is the origin a person opens. API calls stay on c.BaseURL,
// which is localhost for a daemon on this machine. Health advertises the
// Tailscale origin when the daemon is on the tailnet.
func viewerBase(ctx context.Context, c *client.Client) string {
	base := c.BaseURL
	if h, err := c.Health(ctx); err == nil && h.URL != "" {
		base = strings.TrimRight(h.URL, "/")
	}
	return base
}

func streamLink(ctx context.Context, c *client.Client, sessionID, id string) string {
	return daemon.StreamURLSession(viewerBase(ctx, c), sessionID, id)
}
