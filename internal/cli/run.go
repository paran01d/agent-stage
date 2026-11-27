package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/paran01d/agent-stage/internal/client"
	"github.com/paran01d/agent-stage/internal/daemon"
	"github.com/paran01d/agent-stage/internal/store"
)

func cmdRun(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	title := fs.String("title", "", "stream title")
	cwd := fs.String("cwd", "", "working directory")
	open := fs.Bool("open", false, "open this stream in the browser")
	sessionID := fs.String("session", "", "session group (default: GROK_SESSION_ID)")
	sessionTitle := fs.String("session-title", "", "session label")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cmdArgs := fs.Args()
	if len(cmdArgs) == 0 {
		fmt.Fprintln(os.Stderr, "usage: stage run [--title NAME] [--] COMMAND [ARGS...]")
		return 2
	}
	c, err := ensureClient(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if *title == "" {
		*title = splitTitle(cmdArgs)
	}
	wd := *cwd
	if wd == "" {
		wd, _ = os.Getwd()
	}
	req := store.CreateRequest{
		Title:  *title,
		Kind:   store.KindLog,
		Status: store.StatusRunning,
		Meta: map[string]string{
			"cmd":  joinCmd(cmdArgs),
			"cwd":  wd,
			"kind": "run",
		},
	}
	applySession(&req, resolveSession(*sessionID, *sessionTitle))
	st, err := c.Create(ctx, req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintln(os.Stderr, streamLink(ctx, c, st.SessionID, st.ID))
	reveal(ctx, daemon.StreamURLSession(c.BaseURL, st.SessionID, st.ID), st.ID, st.SessionID, *open)

	code := execAndStream(ctx, c, st.ID, wd, cmdArgs)
	if _, err := c.CloseStream(context.Background(), st.ID, code); err != nil {
		fmt.Fprintln(os.Stderr, "close stream:", err)
	}
	return code
}

func cmdLog(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("log", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	title := fs.String("title", "stdin", "stream title")
	id := fs.String("id", "", "existing stream id to append to")
	open := fs.Bool("open", false, "open this stream in the browser")
	sessionID := fs.String("session", "", "session group (default: GROK_SESSION_ID)")
	sessionTitle := fs.String("session-title", "", "session label")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, err := ensureClient(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	streamID := *id
	sess := resolveSession(*sessionID, *sessionTitle)
	if streamID == "" {
		req := store.CreateRequest{
			Title:  *title,
			Kind:   store.KindLog,
			Status: store.StatusRunning,
			Meta:   map[string]string{"kind": "log"},
		}
		applySession(&req, sess)
		st, err := c.Create(ctx, req)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		streamID = st.ID
		sess.ID = st.SessionID
	}
	fmt.Fprintln(os.Stderr, streamLink(ctx, c, sess.ID, streamID))
	reveal(ctx, daemon.StreamURLSession(c.BaseURL, sess.ID, streamID), streamID, sess.ID, *open)

	code := 0
	if err := pump(os.Stdin, os.Stdout, c, streamID); err != nil && err != io.EOF {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	if _, err := c.CloseStream(context.Background(), streamID, code); err != nil {
		fmt.Fprintln(os.Stderr, "close stream:", err)
	}
	return code
}

func execAndStream(ctx context.Context, c *client.Client, streamID, cwd string, argv []string) int {
	cmd := exec.Command(argv[0], argv[1:]...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Stdin = os.Stdin
	cmd.Env = os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	done := make(chan struct{})
	sigc := make(chan os.Signal, 2)
	signal.Notify(sigc, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		select {
		case sig := <-sigc:
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, sig.(syscall.Signal))
			}
		case <-done:
		}
	}()

	errCh := make(chan error, 2)
	go func() { errCh <- pump(stdout, os.Stdout, c, streamID) }()
	go func() { errCh <- pump(stderr, os.Stderr, c, streamID) }()
	_ = <-errCh
	_ = <-errCh
	waitErr := cmd.Wait()
	close(done)
	signal.Stop(sigc)
	if waitErr == nil {
		return 0
	}
	if ee, ok := waitErr.(*exec.ExitError); ok {
		if status, ok := ee.Sys().(syscall.WaitStatus); ok {
			return status.ExitStatus()
		}
		return 1
	}
	fmt.Fprintln(os.Stderr, waitErr)
	return 1
}

func pump(r io.Reader, w io.Writer, c *client.Client, id string) error {
	buf := make([]byte, 16*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if w != nil {
				_, _ = w.Write(chunk)
			}
			if _, aerr := c.Append(context.Background(), id, append([]byte(nil), chunk...)); aerr != nil {
				fmt.Fprintln(os.Stderr, "stage append:", aerr)
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func joinCmd(argv []string) string {
	out := ""
	for i, a := range argv {
		if i > 0 {
			out += " "
		}
		if needsQuote(a) {
			out += "'" + a + "'"
		} else {
			out += a
		}
	}
	return out
}

func needsQuote(s string) bool {
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '"' || r == '\'' {
			return true
		}
	}
	return false
}
