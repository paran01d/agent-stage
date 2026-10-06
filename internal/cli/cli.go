package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/paran01d/agent-stage/internal/config"
	"github.com/paran01d/agent-stage/internal/daemon"
	"github.com/paran01d/agent-stage/internal/store"
)

const usage = `stage — browser companion for CLI coding agents

Usage:
  stage serve [--open] [--foreground]
  stage status
  stage stop
  stage url
  stage run   [--title NAME] [--open] [--cwd DIR] [--] COMMAND [ARGS...]
  stage log   [--title NAME] [--id ID] [--open]
  stage show  [--title NAME] [--kind KIND] [--file PATH] [--url URL] [--open]
  stage list
  stage close <id>
  stage share [--every 30s] [--topic NAME] [--server URL] [--open] <id>
  stage demo  [--open]

Kinds: log, markdown, html, json, image, url, text, diff

Background commands:
  stage run --title "okteto up" -- okteto up account

Pipe a log:
  go test ./... -v 2>&1 | stage log --title "go test"

Show something better in a browser:
  stage show --title "Plan" --kind markdown --file plan.md
  stage show --title "App" --kind url --url http://localhost:3000

Share one stream. The link fragment is the key; ntfy.sh only stores ciphertext:
  stage share s_abc123

Environment:
  AGENT_STAGE_PORT   default 9847
  AGENT_STAGE_BIND   default 127.0.0.1
  AGENT_STAGE_URL    override daemon URL (tests / remote)
  AGENT_STAGE_HOME   default ~/.agent-stage (streams persist here)
  GROK_SESSION_ID    groups streams per Grok session (also CLAUDE_SESSION_ID)
`

func Main() int {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	ctx := context.Background()
	switch cmd {
	case "serve":
		return cmdServe(ctx, args)
	case "status":
		return cmdStatus(ctx)
	case "stop":
		return cmdStop(ctx)
	case "url":
		return cmdURL(ctx)
	case "run":
		return cmdRun(ctx, args)
	case "log":
		return cmdLog(ctx, args)
	case "show":
		return cmdShow(ctx, args)
	case "list":
		return cmdList(ctx)
	case "close":
		return cmdClose(ctx, args)
	case "share":
		return cmdShare(ctx, args)
	case "demo":
		return cmdDemo(ctx, args)
	case "help", "-h", "--help":
		fmt.Fprint(os.Stdout, usage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		return 2
	}
}

func cmdStatus(ctx context.Context) int {
	info, health, ok := daemon.Alive(ctx)
	if !ok {
		fmt.Println("down")
		return 1
	}
	url := config.PublicURL()
	if info != nil && info.URL != "" {
		url = info.URL
	}
	pid := 0
	if health != nil {
		pid = health.PID
	} else if info != nil {
		pid = info.PID
	}
	fmt.Printf("up  %s  pid=%d\n", url, pid)
	return 0
}

func cmdStop(ctx context.Context) int {
	if err := daemon.Stop(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("stopped")
	return 0
}

func cmdURL(ctx context.Context) int {
	url, err := daemon.Ensure(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(url)
	return 0
}

func cmdList(ctx context.Context) int {
	c, err := ensureClient(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	streams, err := c.List(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(streams) == 0 {
		fmt.Println("(no streams)")
		return 0
	}
	for _, st := range streams {
		extra := string(st.Status)
		if st.ExitCode != nil {
			extra += fmt.Sprintf(" exit=%d", *st.ExitCode)
		}
		sess := st.SessionTitle
		if sess == "" {
			sess = st.SessionID
		}
		if sess == "" {
			sess = "-"
		}
		fmt.Printf("%s  %-9s  %-8s  %-24s  %s\n", st.ID, st.Kind, extra, trunc(sess, 24), st.Title)
	}
	return 0
}

func cmdClose(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("close", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	code := fs.Int("code", 0, "exit code")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: stage close <id>")
		return 2
	}
	c, err := ensureClient(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, err := c.CloseStream(ctx, fs.Arg(0), *code); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func parseKindFlag(raw string) (store.Kind, error) {
	return store.ParseKind(raw)
}

func printStreamURL(base, id string) {
	fmt.Fprintln(os.Stderr, daemon.StreamURL(base, id))
}

func maybeOpen(url string, open bool) {
	reveal(context.Background(), url, "", "", open)
}

func reveal(ctx context.Context, url, streamID, sessionID string, open bool) {
	c, err := ensureClient(ctx)
	if err != nil {
		if open {
			_ = daemon.OpenBrowser(url)
		}
		return
	}
	n, ferr := c.Focus(ctx, streamID, sessionID)
	if open && (ferr != nil || n == 0) {
		_ = daemon.OpenBrowser(url)
	}
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func splitTitle(cmd []string) string {
	s := strings.Join(cmd, " ")
	if len(s) > 80 {
		return s[:77] + "..."
	}
	return s
}
