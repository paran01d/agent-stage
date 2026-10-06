package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/paran01d/agent-stage/internal/daemon"
	"github.com/paran01d/agent-stage/internal/share"
)

func cmdShare(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("share", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	every := fs.Duration("every", share.DefaultEvery, "hold live output this long before one ntfy publish")
	topic := fs.String("topic", "", "ntfy topic (default: random, unguessable)")
	server := fs.String("server", defaultNtfy(), "ntfy server base URL")
	viewer := fs.String("viewer", "", "decrypting page URL (default: publish share.html for a public link)")
	open := fs.Bool("open", false, "open the share link in a browser")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: stage share [--every 30s] [--topic NAME] [--server URL] [--open] <id>")
		return 2
	}
	if *every < 0 {
		*every = share.DefaultEvery
	}
	body := map[string]string{}
	if *every > 0 && *every != share.DefaultEvery {
		body["every"] = every.String()
	}
	if strings.TrimSpace(*topic) != "" {
		body["topic"] = strings.TrimSpace(*topic)
	}
	if *server != "" && *server != share.DefaultServer {
		body["server"] = *server
	}
	if strings.TrimSpace(*viewer) != "" {
		body["viewer"] = strings.TrimSpace(*viewer)
	}
	var payload any
	if len(body) > 0 {
		payload = body
	}

	c, err := ensureClient(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	info, err := c.Share(ctx, fs.Arg(0), payload)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintln(os.Stderr, info.URL)
	if info.Live {
		fmt.Fprintf(os.Stderr, "sharing every %s\n", shareEvery(*every))
	} else {
		fmt.Fprintln(os.Stderr, "published")
	}
	if *open {
		_ = daemon.OpenBrowser(info.URL)
	}
	return 0
}

func shareEvery(d time.Duration) string {
	if d <= 0 {
		return share.DefaultEvery.String()
	}
	return d.String()
}

func defaultNtfy() string {
	if v := os.Getenv("AGENT_STAGE_NTFY"); v != "" {
		return v
	}
	return share.DefaultServer
}
