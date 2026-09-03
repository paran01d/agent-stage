package cli

import (
	"context"
	"fmt"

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
