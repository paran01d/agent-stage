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

On this machine the UI is `http://127.0.0.1:9847`. `stage` prints each stream's deep link on stderr. When Tailscale is up that link uses the tailnet IP (`http://100.x.x.x:9847/#g=…&s=…`), or the MagicDNS name when that name resolves, so another of your computers can open it. `--open` still uses localhost on this machine.

Each stream row shows when it opened and how long it has been open. A session chip shows how long since that session last updated. **clean** removes finished streams in the current session. The ▾ next to it removes every stream whose last update is older than 1 hour, 1 day, 7 days, or a duration you type (`12h`, `30m`, `1w`, `1 day`). That includes a stream marked running when its last output is older than the cutoff.

## CLI

| Command | What it does |
|---|---|
| `stage serve [--open]` | Start the daemon (no-op if it is already up) |
| `stage run --title T -- cmd` | Run `cmd`, tee stdout/stderr into a live log |
| `stage log --title T` | Read stdin into a live log |
| `stage show --kind K --file P` | Push a document/image/url into the UI |
| `stage status` / `stage stop` / `stage url` | Daemon control |
| `stage list` / `stage close <id>` | Stream control. `list` shows when each stream opened and how long it has been idle |
| `stage clean --older 1d` | Remove streams with no update for longer than that (`12h`, `30m`, `1w`, `1 day`). A silent "running" stream is included; one that is still writing is kept |
| `stage clean --finished` | Remove streams that are not running, in every session |
| `stage share <id>` | Copy a cloud link for one stream (`stage cloud login` first) |
| `stage save [id]` | Copy one stream into the linked Google Drive folder. With no id, list saved streams |
| `stage files login` | Link this machine to Google Drive (`status` and `logout` too) |
| `stage cloud login --url URL --token TOKEN` | Send this machine's streams to the shared board |
| `stage cloud status` / `logout` / `url` | Pump control |
| `stage demo` | Push a sample log, markdown page, and HTML card |

Kinds: `log`, `markdown` (including ` ```mermaid ` fences), `html`, `json`, `image`, `audio`, `video`, `url`, `text`, `diff`.

Streams are grouped by agent session (`GROK_SESSION_ID` / `CLAUDE_SESSION_ID`, or `--session`). The UI shows one chip per session and only that session's panes. Grok `/rename` (and auto-generated titles) update the chip while the daemon is running.

`--kind` is optional for `show` when `--file` has a known extension.

`--open` only launches a browser if no stage tab is connected. Otherwise the existing tab is reused and switched to the new stream.

## Share one stream

The board that other people, and your other computers, open runs as one container on Cloud Run. Each laptop still runs a local daemon. After `stage cloud login`, that daemon pumps its streams to the container. Agents keep talking to `127.0.0.1:9847`. A cold start does not block `stage run`.

```bash
stage cloud login --url https://….run.app --token "$STAGE_AGENT_TOKEN"
stage share s_abc123
```

`stage share <id>` and the **share** button (`s`) return `https://<board>/s/<token>`. The token is the secret. Opening it shows that one stream in the real UI, including a stream that is still running. A second share of the same stream returns the same link. `stage share --stop <id>` revokes it.

The board itself asks for the agent token once and stores it in a cookie. Share links do not carry that token. Two laptops show up as separate session chips, with the machine name on the chip.

## Save a stream

`stage files login` links this machine to a Google Drive folder named `agent-stage`. The scope is `drive.file`, so the app only sees files it created. The refresh token stays in `~/.agent-stage/google.json`.

```bash
stage files login
stage save s_abc123
```

The **save** button (key `a`) copies that stream. Saving again updates the same Drive file, named `YYYY-MM-DD <title>.<ext>`. **clean** and **remove** still drop the live stream. **Saved** opens the copy, under the stream's own title, after the live stream is gone. **drop** trashes that Drive file.

`stage show` plays `.mp3`, `.wav`, `.ogg`, `.m4a`, `.flac`, `.mp4`, and `.webm`. Text stays capped at 8 MiB. Images, audio, and video may be up to 32 MiB.

One-time setup in the Google Cloud project: enable the Drive API, add this account as a test user on the OAuth consent screen, and create a Desktop client. Put the client id and secret in `STAGE_GOOGLE_CLIENT_ID` and `STAGE_GOOGLE_CLIENT_SECRET`, or in `~/.agent-stage/google-client.json` as `client_id` and `client_secret`.

The cloud board does not get this link. Saved is on the local daemon.

Nothing is sent until you log in. The container is one instance (`--max-instances=1`) with the board in memory, snapshotted to a private GCS bucket about once a second. Deploy it with `make cloud-deploy` (see `scripts/cloud-deploy.sh`). The GCP account is the deploy identity. Viewers use the agent token, not Google sign-in.

## How agents should use it

The bundled skill tells the model:

1. Wrap **long / background** commands with `stage run --title "…" -- …`
2. Use `stage show` for markdown, HTML mocks, JSON, screenshots, diffs, and preview URLs
3. Do **not** dump those logs into the chat
4. Leave short commands (`ls`, `git status`, `rg`) in the terminal

The plugin also starts the daemon on session start (`stage url`) without opening a window.

## HTTP API

The daemon listens on `127.0.0.1:9847` (override with `AGENT_STAGE_PORT` / `AGENT_STAGE_BIND`). When Tailscale is running it also listens on this machine's tailnet address, so another of your computers can open `http://<tailscale-ip>:9847`. The printed link uses the MagicDNS name only when that name resolves. `AGENT_STAGE_TAILSCALE=0` keeps it on localhost only. The tailnet listener has the same open access as localhost.

- `GET /api/v1/health`
- `GET|POST /api/v1/streams`
- `POST /api/v1/clean` — `{ "older_than": "1d" }` and/or `{ "finished": true }`
- `GET|PATCH|DELETE /api/v1/streams/{id}`
- `POST /api/v1/streams/{id}/append`
- `GET|PUT /api/v1/streams/{id}/content`
- `POST /api/v1/session` — set a session group's title (`session_id`, `title`)
- `GET /api/v1/events` — SSE (`snapshot`, `created`, `append`, `updated`, `closed`, `deleted`, `session`, `focus`)

The daemon binds to localhost, and to the Tailscale address when that network is up. Stream metadata and bodies are stored under `~/.agent-stage/streams/` so a browser refresh or daemon restart keeps the panes. After `stage cloud login`, the daemon also pumps those streams to the Cloud Run board. The tailnet address is for your own computers. Share links for anyone else still come from the cloud board.

Cloud Run sets `STAGE_AGENT_TOKEN`, `STAGE_DATA_BUCKET`, and `PORT`. `STAGE_PUBLIC_URL` is the origin embedded in share links.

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
| `STAGE_GOOGLE_CLIENT_ID` | Desktop OAuth client for `stage files login` |
| `STAGE_GOOGLE_CLIENT_SECRET` | Desktop OAuth secret for `stage files login` |
