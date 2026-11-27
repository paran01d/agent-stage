package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/paran01d/agent-stage/internal/cloudsync"
	"github.com/paran01d/agent-stage/internal/config"
	"github.com/paran01d/agent-stage/internal/daemon"
	"github.com/paran01d/agent-stage/internal/gcs"
	"github.com/paran01d/agent-stage/internal/server"
	"github.com/paran01d/agent-stage/internal/share"
	"github.com/paran01d/agent-stage/internal/store"
	"github.com/paran01d/agent-stage/web"
)

func serveCloud(ctx context.Context) int {
	dir := config.DataDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	bucket := gcs.New(config.DataBucket())
	holder := cloudHolder()
	lock := cloudsync.NewLock(bucket, cloudsync.LockName, holder, 30*time.Second)
	flusher := cloudsync.NewFlusher(bucket, cloudsync.Prefix, dir)

	st := store.New()
	srv := server.New(st, web.FS)
	srv.Token = config.AgentToken()
	srv.PublicURL = config.StagePublicURL()
	srv.WaitReady = true
	book := share.NewBook(filepath.Join(dir, "shares.json"))
	srv.Shares = book

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	srv.SetBaseContext(runCtx)

	ln, err := daemon.Listen()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()
	fmt.Fprintf(os.Stderr, "agent-stage listening on %s\n", config.ListenAddr())

	go runBoard(runCtx, cancel, srv, book, bucket, lock, flusher, dir)

	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, syscall.SIGINT, syscall.SIGTERM)
	status := 0
	select {
	case sig := <-sigc:
		fmt.Fprintf(os.Stderr, "received %s, shutting down\n", sig)
	case err := <-errCh:
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			status = 1
		}
	case <-runCtx.Done():
		if ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "board stopped")
			status = 1
		}
	}
	cancel()
	shut, shutCancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer shutCancel()
	if err := flusher.Flush(shut); err != nil {
		fmt.Fprintf(os.Stderr, "final flush: %v\n", err)
	}
	if err := lock.Release(shut); err != nil {
		fmt.Fprintf(os.Stderr, "unlock: %v\n", err)
	}
	_ = srv.Shutdown(shut)
	return status
}

func runBoard(ctx context.Context, cancel context.CancelFunc, srv *server.Server, book *share.Book, bucket *gcs.Client, lock *cloudsync.Lock, flusher *cloudsync.Flusher, dir string) {
	deadline := time.Now().Add(3 * time.Minute)
	for {
		err := lock.Acquire(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return
		}
		if time.Now().After(deadline) {
			srv.Logger.Printf("lock: %v", err)
			cancel()
			return
		}
		srv.Logger.Printf("waiting for board lock: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
	if err := cloudsync.Hydrate(ctx, bucket, cloudsync.Prefix, dir); err != nil {
		srv.Logger.Printf("hydrate: %v", err)
		cancel()
		return
	}
	loaded, err := store.Open(dir)
	if err != nil {
		srv.Logger.Printf("store: %v", err)
		cancel()
		return
	}
	if err := book.Load(); err != nil {
		srv.Logger.Printf("shares: %v", err)
		cancel()
		return
	}
	srv.Store = loaded
	srv.SetReady(true)
	srv.Logger.Printf("board ready")

	flushTick := time.NewTicker(time.Second)
	defer flushTick.Stop()
	refreshTick := time.NewTicker(10 * time.Second)
	defer refreshTick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-flushTick.C:
			if err := flusher.Flush(ctx); err != nil && ctx.Err() == nil {
				srv.Logger.Printf("flush: %v", err)
			}
		case <-refreshTick.C:
			if err := lock.Refresh(ctx); err != nil && ctx.Err() == nil {
				srv.Logger.Printf("lock lost: %v", err)
				srv.SetReady(false)
				cancel()
				return
			}
		}
	}
}

func cloudHolder() string {
	host, _ := os.Hostname()
	var b [4]byte
	_, _ = rand.Read(b[:])
	return host + "-" + hex.EncodeToString(b[:])
}
