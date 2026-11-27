package cli

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/paran01d/agent-stage/internal/daemon"
)

func cmdShare(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("share", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	stop := fs.Bool("stop", false, "revoke the share link")
	open := fs.Bool("open", false, "open the share link in a browser")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: stage share [--stop] [--open] <id>")
		return 2
	}
	c, err := ensureClient(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	id := fs.Arg(0)
	if *stop {
		if err := c.Unshare(ctx, id); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Fprintln(os.Stderr, "revoked")
		return 0
	}
	info, err := c.Share(ctx, id, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintln(os.Stderr, info.URL)
	if info.Live {
		fmt.Fprintln(os.Stderr, "live")
	}
	if *open {
		_ = daemon.OpenBrowser(info.URL)
	}
	return 0
}
