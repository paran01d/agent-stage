---
name: agent-stage
description: >
  Stream long-running and background command output, plus markdown/HTML/JSON/image/diff/preview
  URLs, to a local browser companion instead of dumping it in the chat. Use when starting
  background commands, tailing logs, running tests/builds/okteto/docker/dev servers, showing
  a preview in the browser, or when the user says /stage, "open the log", "watch this in the
  browser", or "show this in a window".
when-to-use: >
  Background commands, streaming logs, okteto, docker compose, test suites, builds, dev
  servers, markdown or HTML previews, coverage reports, screenshots, diffs, JSON dumps,
  /stage, watch in browser.
user-invocable: true
argument-hint: "[run|show|open] [args]"
---

# agent-stage

Local companion app. Agents write to it with the `stage` CLI. The human opens the stream URL `stage` prints on stderr.

Stdout of wrapped commands is still teed to the terminal — you can read errors. The browser is for the human.

## Check it exists

```bash
command -v stage && stage status
```

If missing, say so and point at `~/Projects/agent-stage` (`make install`). Do not invent an alternative viewer.

`stage run`, `stage log`, and `stage show` start the daemon themselves. They pick up `GROK_SESSION_ID` / `CLAUDE_SESSION_ID` automatically so each agent session gets its own tab group in the UI.

Do **not** run `xdg-open`, `open`, or `stage serve --open` if a stage tab is already up — the existing tab is reused and switched to the new stream. Print the URL from stderr as written. When Tailscale is up it is a tailnet address (`http://100.x.x.x:9847/#g=…&s=…`, or `http://<host>.ts.net:9847/#g=…&s=…` when MagicDNS resolves) and opens from your other computers. Only use `--open` when `stage status` is down **and** the user asked to watch. Commands on this machine still talk to `127.0.0.1:9847`. Leave `AGENT_STAGE_URL` unset.

## Wrap long / background commands

Use this instead of a raw background command whenever the user would want to watch the output:

```bash
stage run --title "short label" -- <command> <args...>
```

Examples:

```bash
stage run --title "okteto up account" -- okteto up account
stage run --title "go test ./..." -- go test ./... -count=1
stage run --title "npm run dev" -- npm run dev
```

Run that as a **background command** in your harness (`background: true`, `run_in_background`, etc.). Do not paste the log into chat. Quote a few relevant lines only if you need them to decide what to do next.

## Pipe an already-running log

```bash
<command> 2>&1 | stage log --title "short label"
```

## Show something better in a browser

```bash
stage show --title "Plan" --kind markdown --file ./plan.md   # mermaid fences render as diagrams
stage show --title "Mock" --kind html --file ./mock.html
stage show --title "Payload" --kind json --file ./body.json
stage show --title "Screenshot" --kind image --file ./shot.png
stage show --title "Clip" --kind audio --file ./take.wav
stage show --title "Diff" --kind diff --file ./changes.diff
stage show --title "App" --kind url --url http://localhost:3000
```

Kind is inferred from `--file` extension when omitted. Stdin works without `--file`. `.mp3`, `.wav`, `.ogg`, `.m4a`, `.flac` are audio. `.mp4` and `.webm` are video.

## Save a stream the human wants to keep

The human links Google Drive once with `stage files login`. When they ask to keep an image, sound, or clip, save that stream:

```bash
stage save <id>
```

The id is the `s_…` segment of the stream URL. Saving again updates the same Drive file.

## Do not wrap

Short, interactive, or already-small commands: `ls`, `git status`, `rg`, one-shot `curl`, file reads. Those stay in the terminal.

## If the user runs /stage

- no args → `stage serve --open`
- `demo` → `stage demo --open`
- otherwise treat the rest as `stage run --title "…" -- …`
