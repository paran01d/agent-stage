package cli

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/paran01d/agent-stage/internal/archive"
	"github.com/paran01d/agent-stage/internal/cloudlink"
	"github.com/paran01d/agent-stage/internal/config"
	"github.com/paran01d/agent-stage/internal/daemon"
	"github.com/paran01d/agent-stage/internal/drive"
	cloudpump "github.com/paran01d/agent-stage/internal/pump"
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
	if config.Cloud() {
		return serveCloud(ctx)
	}

	if !*foreground && !*backgroundChild {
		if info, _, ok := daemon.Alive(ctx); ok {
			url := config.PublicURL()
			if info != nil && info.URL != "" {
				url = info.URL
			}
			fmt.Println(url)
			if info != nil && info.TailscaleURL != "" {
				fmt.Println(info.TailscaleURL)
			}
			maybeOpen(url, *open)
			return 0
		}
	}

	ln, tsLn, ts, err := daemon.ListenAll()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	info := daemon.Info{
		PID:          os.Getpid(),
		Addr:         ln.Addr().String(),
		URL:          config.PublicURL(),
		TailscaleURL: tailscaleURL(ts),
		StartedAt:    time.Now().UTC(),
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
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	syncGrokSessionTitles(st)
	go watchGrokSessionTitles(runCtx, st)

	srv := server.New(st, web.FS)
	srv.ViewerURL = info.TailscaleURL
	book := archive.NewBook(config.ArchivePath())
	if err := book.Load(); err != nil {
		fmt.Fprintf(os.Stderr, "archive index: %v\n", err)
	}
	srv.Archive = book
	creds, err := config.LoadGoogleClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "google client: %v\n", err)
	}
	srv.Drive = drive.New(drive.Options{
		ClientID: creds.ClientID,
		Secret:   creds.ClientSecret,
		Load:     config.LoadGoogle,
		Store:    config.SaveGoogle,
	})
	srv.SetBaseContext(runCtx)
	ctrl := cloudpump.NewController(st)
	srv.Cloud = ctrl
	srv.Shares = cloudpump.NewRemote(ctrl)
	if cfg, err := config.LoadCloud(); err == nil && cfg.URL != "" && cfg.Token != "" {
		ctrl.Configure(runCtx, cloudlink.Link{URL: cfg.URL, Token: cfg.Token, Machine: cfg.Machine})
	}
	errCh := make(chan error, 2)
	go func() {
		errCh <- srv.Serve(ln)
	}()
	if tsLn != nil {
		go func() {
			errCh <- srv.Serve(tsLn)
		}()
	}

	fmt.Fprintf(os.Stderr, "agent-stage listening on %s\n", info.URL)
	if info.TailscaleURL != "" {
		fmt.Fprintf(os.Stderr, "agent-stage tailscale %s\n", info.TailscaleURL)
	}
	maybeOpen(info.URL, *open)

	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, syscall.SIGINT, syscall.SIGTERM)
	select {
	case sig := <-sigc:
		fmt.Fprintf(os.Stderr, "received %s, shutting down\n", sig)
	case err := <-errCh:
		cancel()
		_ = os.Remove(config.DaemonPath())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	cancel()
	_ = srv.Close()
	_ = os.Remove(config.DaemonPath())
	return 0
}

func tailscaleURL(ts config.TailscaleEndpoint) string {
	host := ts.AdvertiseHost(dnsNameResolves(ts.DNSName))
	if host == "" {
		return ""
	}
	return "http://" + host + ":" + config.Port()
}

func dnsNameResolves(name string) bool {
	if name == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupHost(ctx, name)
	return err == nil && len(addrs) > 0
}
