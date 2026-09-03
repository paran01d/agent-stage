package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/paran01d/agent-stage/internal/config"
	"github.com/paran01d/agent-stage/internal/daemon"
	"github.com/paran01d/agent-stage/internal/server"
	"github.com/paran01d/agent-stage/internal/store"
	"github.com/paran01d/agent-stage/web"
)

func cmdServe(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	open := fs.Bool("open", false, "open the UI in a browser")
	foreground := fs.Bool("foreground", false, "always run in this process")
	backgroundChild := fs.Bool("background-child", false, "internal: detached daemon process")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if !*foreground && !*backgroundChild {
		if info, _, ok := daemon.Alive(ctx); ok {
			url := config.PublicURL()
			if info != nil && info.URL != "" {
				url = info.URL
			}
			fmt.Println(url)
			maybeOpen(url, *open)
			return 0
		}
	}

	ln, err := daemon.Listen()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	info := daemon.Info{
		PID:       os.Getpid(),
		Addr:      ln.Addr().String(),
		URL:       config.PublicURL(),
		StartedAt: time.Now().UTC(),
	}
	if err := daemon.WriteInfo(info); err != nil {
		_ = ln.Close()
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	st, err := store.Open(config.StreamsDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "persist disabled: %v\n", err)
		st = store.New()
	}
	srv := server.New(st, web.FS)
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	fmt.Fprintf(os.Stderr, "agent-stage listening on %s\n", info.URL)
	maybeOpen(info.URL, *open)

	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, syscall.SIGINT, syscall.SIGTERM)
	select {
	case sig := <-sigc:
		fmt.Fprintf(os.Stderr, "received %s, shutting down\n", sig)
	case err := <-errCh:
		_ = os.Remove(config.DaemonPath())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	_ = srv.Close()
	_ = os.Remove(config.DaemonPath())
	return 0
}
