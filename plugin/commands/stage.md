---
name: stage
description: Open the agent-stage browser companion, or stream a command / file into it. Use when the user runs /stage.
argument-hint: "[run|show|open|demo] [args]"
---

# /stage

The `stage` CLI is a local browser companion. Print the URL `stage` writes to stderr. When Tailscale is up that URL is the tailnet address (`http://100.x.x.x:9847/#g=…&s=…`, or a `*.ts.net` name when MagicDNS resolves).

## Arguments

Treat `$ARGUMENTS` as one of:

- empty, `open`, or `ui` — run `stage serve --open` and tell the user the URL
- `demo` — run `stage demo --open`
- `run ...` — wrap the rest as `stage run -- ...` (background if it is a long command)
- `show ...` — pass through to `stage show ...`
- anything else — treat it as a command to `stage run --title "$ARGUMENTS" -- $ARGUMENTS`

If `stage` is not on `PATH`, tell the user to install it from the agent-stage project (`make install`).
