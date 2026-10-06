# agent-stage

**This is an AI-generated project.** The code, user interface, documentation, and design in this repository were produced by coding agents. They were not written by hand.

A small local companion for CLI coding agents (Grok Build, Claude Code, Cursor, and anything else that can run a shell).

When an agent starts a long background command — `okteto up`, a test suite, `npm run dev` — it wraps the command with `stage run`. Output still goes to the terminal (so the agent can read it) and **also** streams into a browser window. The same app can show markdown, HTML, JSON, images, diffs, and an embedded preview URL, which are all a poor fit for a chat transcript.

```
agent  --stage run / stage show-->  127.0.0.1:9847  -->  your browser
         (stdout still teed)
```

![Streaming an okteto / Next.js log, grouped by Grok session](docs/screenshots/logs.png)

![Markdown with a table and mermaid diagram](docs/screenshots/markdown.png)

## Install

```bash
cd ~/Projects/agent-stage
make install
```

That puts `stage` on `~/.local/bin`. Then hook it into the agents you use:

```bash
make install-skills
```

This symlinks the skill into `~/.grok/skills`, `~/.claude/skills`, and `~/.cursor/skills` when those directories exist.

### Grok Build plugin

```bash
grok plugin marketplace add ~/Projects/agent-stage
grok plugin install agent-stage --trust
```

### Claude Code plugin

```bash
claude plugin marketplace add ~/Projects/agent-stage
claude plugin install agent-stage
```

## Try it

```bash
stage demo --open
```

Or:

```bash
stage serve --open
stage run --title "tests" -- go test ./...
```

The UI is `http://127.0.0.1:9847`. Each stream has a deep link, `http://127.0.0.1:9847/#s=s_…`, which `stage` prints on stderr.

## CLI

| Command | What it does |
|---|---|
| `stage serve [--open]` | Start the daemon (no-op if it is already up) |
| `stage run --title T -- cmd` | Run `cmd`, tee stdout/stderr into a live log |
| `stage log --title T` | Read stdin into a live log |
| `stage show --kind K --file P` | Push a document/image/url into the UI |
| `stage status` / `stage stop` / `stage url` | Daemon control |
| `stage list` / `stage close <id>` | Stream control |
| `stage share <id>` | Publish one stream to [ntfy.sh](https://ntfy.sh) |
| `stage demo` | Push a sample log, markdown page, and HTML card |

Kinds: `log`, `markdown` (including ` ```mermaid ` fences), `html`, `json`, `image`, `url`, `text`, `diff`.

Streams are grouped by agent session (`GROK_SESSION_ID` / `CLAUDE_SESSION_ID`, or `--session`). The UI shows one chip per session and only that session's panes. Grok `/rename` (and auto-generated titles) update the chip while the daemon is running.

`--kind` is optional for `show` when `--file` has a known extension.

`--open` only launches a browser if no stage tab is connected. Otherwise the existing tab is reused and switched to the new stream.

## Share one stream

`stage share <id>` publishes that stream to the public ntfy.sh server and prints a link. The same action is the **share** button on the open pane (`s`). Sharing a stream that is already shared returns the same link. The daemon keeps following a live stream after the command returns. Nothing else is sent unless you share.

Each message is sealed with AES-GCM before it is published. The key is only in the link fragment (`#k=…`), which is not sent to ntfy or to the page host. Anyone with the full link can read the stream. ntfy.sh stores ciphertext and can see the topic name.

The link opens a small decrypting page. That page is a static file (uploaded to litterbox.catbox.moe, kept about 60 hours and reused). If that upload fails, the link is the same page on this machine at `/share`, which only works here. Opening the bare ntfy topic shows ciphertext.

A finished stream is one message. A stream that is still running is followed until it exits (or you interrupt `stage share`). Live output is held on the machine and published as a single message every 30 seconds (`--every`). ntfy.sh only accepts about 4KB inline, so a window bigger than that keeps the newest bytes and prefixes how much was left out. One publish per window stays inside the public server's per-IP rate limit.

## How agents should use it

The bundled skill tells the model:

1. Wrap **long / background** commands with `stage run --title "…" -- …`
2. Use `stage show` for markdown, HTML mocks, JSON, screenshots, diffs, and preview URLs
3. Do **not** dump those logs into the chat
4. Leave short commands (`ls`, `git status`, `rg`) in the terminal

The plugin also starts the daemon on session start (`stage url`) without opening a window.

## HTTP API

The daemon listens on `127.0.0.1:9847` (override with `AGENT_STAGE_PORT` / `AGENT_STAGE_BIND`).

- `GET /api/v1/health`
- `GET|POST /api/v1/streams`
- `GET|PATCH|DELETE /api/v1/streams/{id}`
- `POST /api/v1/streams/{id}/append`
- `GET|PUT /api/v1/streams/{id}/content`
- `POST /api/v1/session` — set a session group's title (`session_id`, `title`)
- `GET /api/v1/events` — SSE (`snapshot`, `created`, `append`, `updated`, `closed`, `deleted`, `session`, `focus`)

The daemon binds to localhost. Stream metadata and bodies are stored under `~/.agent-stage/streams/` so a browser refresh or daemon restart keeps the panes. `stage share` is the only command that sends a stream off the machine.

## Layout

```
cmd/stage/          CLI entrypoint
internal/           daemon, HTTP server, in-memory store
web/                embedded UI (no build step)
plugin/             Grok + Claude plugin (skill, /stage command, session hook)
```

## Config

| Env | Default |
|---|---|
| `AGENT_STAGE_PORT` | `9847` |
| `AGENT_STAGE_BIND` | `127.0.0.1` |
| `AGENT_STAGE_URL` | `http://127.0.0.1:$PORT` |
| `AGENT_STAGE_HOME` | `~/.agent-stage` |
