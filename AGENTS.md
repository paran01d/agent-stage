# agent-stage

Local browser companion for CLI coding agents. Zero Go dependencies. UI is static files embedded from `web/`.

- Binary: `./bin/stage` (`make build`)
- Tests: `go test ./...`
- Do not add a JS bundler or npm dependencies
- Keep the CLI the interface; do not require MCP for the happy path
