# Testing and verification

Follow these procedures to run default checks, isolate local server tests, and execute full runtime verification.

## Run default checks

Run the Go test suite with the race detector, static vetting, and static binary build from the repository root.

```sh
go test -race ./...
go vet ./...
CGO_ENABLED=0 go build -o /tmp/databay-check ./cmd/databay && rm -f /tmp/databay-check
```

## Package test coverage

| Package | Test file | Tested behavior |
| --- | --- | --- |
| `cmd/databay` | `cmd/databay/main_test.go` | `TestParseInterspersed` (interspersed flags and positional arguments) |
| `internal/store` | `internal/store/sqlite_test.go` | `TestCommitAnnotateEventsArtifactsViewsAndQueries` (SQLite persistence, FTS5, metrics, events, artifacts, views, stats, idempotent re-commit) |
| `internal/server` | `internal/server/server_test.go` | `TestAuthAndOriginGuards`, `TestWebUIRoutesAndRoleHeader`, `TestTusResumableUploadCommitRangeDownloadAndMCP` (bind security, bearer roles, `X-Databay-Role`, Origin guard, Web UI routes, tus resume, Range download, 8 MCP tools) |
| `internal/webui` | `internal/webui/webui_test.go` | `TestIndexAndAssetsHandlers` (embedded HTML shell headers/CSP and static CSS/JS asset serving) |
| `internal/client` | `internal/client/client_test.go` | `TestPushDedupAndPullReadThroughCache` (chunked push, SHA-256 deduplication, read-through cache hits) |
| `internal/blob` | None | Covered indirectly by `internal/server` and `internal/client` tests |
| `internal/inspect` | None | Covered indirectly by `internal/store` and `internal/server` tests |
| `internal/model` | None | Covered indirectly by all test packages |

## Isolate live test runs

When testing a compiled `databay` binary locally, prevent shared state collisions with these isolation rules.

1. Create a fresh temporary root with `mktemp -d` for `--data-dir`, `--cache-dir`, and proof artifacts.
2. Bind to an unused loopback address (`127.0.0.1:<port>`).
3. Pass explicit `--token` and `--read-token` values instead of reusing production or `.env` secrets.
4. Stop only the child server PID started by your run. Never run global process kills (`pkill databay` or `killall databay`).

Multiple `databay serve` instances can run concurrently on the same host when each uses a distinct `--data-dir` and `--listen` port.

## Live runtime and deployment checks

Run the [verify-databay](../.agents/skills/verify-databay/SKILL.md) workflow when changes touch HTTP handlers, tus uploads, `/mcp` tools, CLI commands, or storage.

Container and service checks (`docker compose up -d --build`, `deploy/databay.service`, and `deploy/com.databay.server.plist`) require a Docker daemon or host service privileges and are outside default local checks.
