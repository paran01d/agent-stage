package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/paran01d/agent-stage/internal/daemon"
	"github.com/paran01d/agent-stage/internal/store"
)

func cmdDemo(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	open := fs.Bool("open", false, "open the UI")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, err := ensureClient(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	maybeOpen(c.BaseURL, *open)
	sess := detectSession()

	notesReq := store.CreateRequest{
		Title:       "What is agent-stage?",
		Kind:        store.KindMarkdown,
		Status:      store.StatusDone,
		ContentType: "text/markdown; charset=utf-8",
	}
	applySession(&notesReq, sess)
	notes, err := c.Create(ctx, notesReq)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_, _ = c.SetContent(ctx, notes.ID, []byte(demoMarkdown), "text/markdown; charset=utf-8")

	htmlReq := store.CreateRequest{
		Title:       "HTML preview",
		Kind:        store.KindHTML,
		Status:      store.StatusDone,
		ContentType: "text/html; charset=utf-8",
	}
	applySession(&htmlReq, sess)
	html, err := c.Create(ctx, htmlReq)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_, _ = c.SetContent(ctx, html.ID, []byte(demoHTML), "text/html; charset=utf-8")

	logReq := store.CreateRequest{
		Title:  "demo build",
		Kind:   store.KindLog,
		Status: store.StatusRunning,
		Meta:   map[string]string{"cmd": "stage demo"},
	}
	applySession(&logReq, sess)
	logStream, err := c.Create(ctx, logReq)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintln(os.Stderr, daemon.StreamURLSession(c.BaseURL, logStream.SessionID, logStream.ID))
	reveal(ctx, daemon.StreamURLSession(c.BaseURL, logStream.SessionID, logStream.ID), logStream.ID, logStream.SessionID, false)

	lines := []string{
		"\x1b[90m[stage]\x1b[0m starting demo build\n",
		"\x1b[36m==>\x1b[0m compiling cmd/stage\n",
		"\x1b[32m✔\x1b[0m go build ok\n",
		"\x1b[36m==>\x1b[0m running tests\n",
		"=== RUN   TestStoreCreateAndAppend\n",
		"--- PASS: TestStoreCreateAndAppend (0.00s)\n",
		"=== RUN   TestServerSSE\n",
		"--- PASS: TestServerSSE (0.01s)\n",
		"\x1b[32mPASS\x1b[0m\n",
		"\x1b[1mok  \x1b[0mgithub.com/paran01d/agent-stage/internal/store\t0.012s\n",
		"\x1b[33mwarn\x1b[0m coverage 0% — this is a demo\n",
		"\x1b[32m✔ demo complete\x1b[0m\n",
	}
	for _, line := range lines {
		if _, err := c.Append(ctx, logStream.ID, []byte(line)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		time.Sleep(180 * time.Millisecond)
	}
	if _, err := c.CloseStream(ctx, logStream.ID, 0); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintln(os.Stderr, c.BaseURL)
	return 0
}

const demoMarkdown = `# agent-stage

A local browser companion for CLI coding agents.

## When to use it

- Long **background commands** (okteto, tests, builds, docker)
- Output that is ugly in a terminal: **markdown**, **HTML**, **JSON**, **images**, **diffs**
- A running **preview URL** the human should look at

## Commands

` + "```" + `bash
stage run --title "okteto up" -- okteto up account
go test ./... -v 2>&1 | stage log --title "go test"
stage show --title "Plan" --kind markdown --file plan.md
stage show --title "App" --kind url --url http://localhost:3000
` + "```" + `

The agent still sees stdout. The browser is for you.

## Mermaid

` + "```" + `mermaid
flowchart LR
  agent["CLI agent"] -->|stage run / show| stage["agent-stage"]
  stage -->|SSE| browser["browser"]
` + "```" + `
`

const demoHTML = `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<title>agent-stage preview</title>
<style>
  html, body { margin: 0; background: #0b1220; color: #e8edf5; font: 16px/1.5 ui-sans-serif, system-ui; }
  main { max-width: 40rem; margin: 3rem auto; padding: 0 1.5rem; }
  .card { background: #151b27; border: 1px solid #2a3344; border-radius: 16px; padding: 1.5rem 1.75rem; }
  h1 { font-size: 1.4rem; margin: 0 0 .5rem; }
  p { color: #9aa6b8; margin: 0; }
  kbd { font: 13px ui-monospace, monospace; background: #0b1220; border: 1px solid #2a3344; border-radius: 6px; padding: .1rem .4rem; }
</style>
<main>
  <div class="card">
    <h1>HTML landed in the browser.</h1>
    <p>Agents can push mocks, coverage reports, and other pages with <kbd>stage show --kind html</kbd>.</p>
  </div>
</main>
</html>
`
