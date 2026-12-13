package cli

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/paran01d/agent-stage/internal/client"
	"github.com/paran01d/agent-stage/internal/config"
	"github.com/paran01d/agent-stage/internal/daemon"
	"github.com/paran01d/agent-stage/internal/drive"
)

func cmdFiles(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: stage files login|status|logout")
		return 2
	}
	switch args[0] {
	case "login":
		return cmdFilesLogin(ctx)
	case "status":
		return cmdFilesStatus()
	case "logout":
		return cmdFilesLogout()
	default:
		fmt.Fprintf(os.Stderr, "unknown files command %q\n", args[0])
		return 2
	}
}

func cmdFilesLogin(ctx context.Context) int {
	creds, err := config.LoadGoogleClient()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if creds.ClientID == "" || creds.ClientSecret == "" {
		fmt.Fprintln(os.Stderr, config.ErrGoogleClient)
		return 1
	}
	verifier, err := randomToken(32)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	state, err := randomToken(16)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	port := ln.Addr().(*net.TCPAddr).Port
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	authURL := drive.AuthURL(creds.ClientID, redirect, state, drive.Challenge(verifier))

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	// outcome is filled after the token is saved, so the page reports that result.
	outcomeCh := make(chan loginOutcome, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != state {
			writeLoginPage(w, http.StatusBadRequest, false, "Login didn't match", "This page is from an older attempt. Run stage files login again.")
			errCh <- fmt.Errorf("state mismatch")
			return
		}
		if e := r.URL.Query().Get("error"); e != "" {
			writeLoginPage(w, http.StatusBadRequest, false, "Google refused the login", loginErrText(e))
			errCh <- fmt.Errorf("google: %s", e)
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			writeLoginPage(w, http.StatusBadRequest, false, "Google sent no code", "Run stage files login again.")
			errCh <- fmt.Errorf("missing code")
			return
		}
		codeCh <- code
		select {
		case out := <-outcomeCh:
			if out.err != nil {
				writeLoginPage(w, http.StatusBadGateway, false, "Drive was not linked", "Google accepted the login, but stage could not finish. The terminal has the detail.")
				return
			}
			detail := "You can close this tab. Saved streams go to a Drive folder named agent-stage."
			if out.email != "" {
				detail = "Signed in as " + out.email + ". " + detail
			}
			writeLoginPage(w, http.StatusOK, true, "Drive is linked", detail)
		case <-r.Context().Done():
		case <-time.After(2 * time.Minute):
			writeLoginPage(w, http.StatusGatewayTimeout, false, "Drive was not linked", "Saving the link took too long. Run stage files login again.")
		}
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()

	fmt.Fprintln(os.Stderr, authURL)
	if err := daemon.OpenBrowser(authURL); err != nil {
		fmt.Fprintf(os.Stderr, "open a browser to the url above (%v)\n", err)
	}

	wait, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var code string
	select {
	case code = <-codeCh:
	case err := <-errCh:
		fmt.Fprintln(os.Stderr, err)
		return 1
	case <-wait.Done():
		fmt.Fprintln(os.Stderr, "login cancelled")
		return 1
	case <-time.After(3 * time.Minute):
		fmt.Fprintln(os.Stderr, "timed out waiting for Google")
		return 1
	}

	linkCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	api := drive.New(drive.Options{ClientID: creds.ClientID, Secret: creds.ClientSecret})
	cfg, err := api.Link(linkCtx, code, redirect, verifier)
	if err != nil {
		outcomeCh <- loginOutcome{err: err}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := config.SaveGoogle(cfg); err != nil {
		outcomeCh <- loginOutcome{err: err}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	outcomeCh <- loginOutcome{email: cfg.Email}
	if cfg.Email != "" {
		fmt.Printf("linked %s\n", cfg.Email)
	} else {
		fmt.Println("linked")
	}
	return 0
}

func cmdFilesStatus() int {
	cfg, err := config.LoadGoogle()
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Println("not linked")
			return 1
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if !cfg.Linked() {
		fmt.Println("not linked")
		return 1
	}
	if cfg.Email != "" {
		fmt.Printf("linked %s\n", cfg.Email)
	} else {
		fmt.Println("linked")
	}
	return 0
}

func cmdFilesLogout() int {
	if err := config.DeleteGoogle(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("unlinked")
	return 0
}

func cmdSave(ctx context.Context, args []string) int {
	c, err := ensureClient(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(args) == 0 {
		items, err := c.Archive(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if len(items) == 0 {
			fmt.Println("(nothing saved)")
			return 0
		}
		for _, rec := range items {
			fmt.Printf("%s  %-8s  %s\n", rec.StreamID, rec.Kind, rec.Title)
		}
		return 0
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: stage save [<id>]")
		return 2
	}
	c.HTTP = &http.Client{Timeout: 2 * time.Minute}
	rec, err := c.SaveStream(ctx, args[0])
	if err != nil {
		if client.StatusCode(err) == http.StatusConflict {
			fmt.Fprintln(os.Stderr, "link Google Drive with: stage files login")
			return 1
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("saved %s  %s\n", rec.StreamID, rec.Name)
	if rec.WebViewLink != "" {
		fmt.Println(rec.WebViewLink)
	}
	return 0
}

func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
