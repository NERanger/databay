# databay contracts

This document is the reference for active configuration, HTTP REST, tus 1.0.0, MCP, CLI, deployment, and SQLite contracts in `databay`.

## Configuration and environment variables

### Server flags and environment (`databay serve`)

Non-empty repeatable CLI flags override CSV environment variables. Defaults and parsing live in `cmd/databay/main.go`.

| Flag | Env var | Default | Meaning |
| --- | --- | --- | --- |
| `--listen` | `DATABAY_LISTEN` | `127.0.0.1:8770` | HTTP bind address |
| `--data-dir` | `DATABAY_DATA_DIR` | `./data` | Root directory for `databay.db`, `blobs/`, and `staging/tus/` |
| `--public-url` | `DATABAY_PUBLIC_URL` | Empty | External base URL advertised in `/mcp` tool responses |
| `--token` | `DATABAY_TOKENS` | Empty | Repeatable flag or CSV list of read+write bearer tokens |
| `--read-token` | `DATABAY_READ_TOKENS` | Empty | Repeatable flag or CSV list of read-only bearer tokens |
| `--allowed-origin` | `DATABAY_ALLOWED_ORIGINS` | Empty | Repeatable flag or CSV list of allowed `/mcp` `Origin` values (`*`, `scheme://host[:port]`, or `scheme://host:*`). Empty allows `http`/`https` on `localhost`, `127.0.0.1`, or `::1` |
| `--allow-insecure-no-auth` | None | `false` | Permits non-loopback bind and unauthenticated writes without tokens |

### Client flags and environment

Parsed in `internal/client/client.go` (`client.New`).

| Flag | Env var | Default | Meaning |
| --- | --- | --- | --- |
| `--url` | `DATABAY_URL` | Required | Base server URL |
| `--token` | `DATABAY_TOKEN` | Empty | Bearer token sent in `Authorization` header |
| `--cache-dir` | `DATABAY_CACHE_DIR` | `$HOME/.cache/databay` (fallback `$TMPDIR/databay-cache`) | Local cache root for `databay pull` |

### Deployment manifests

- `Dockerfile`: two-stage build (`golang:alpine` to `alpine:3.21`), user `databay` (UID `10001`), volume `/data`, port `8770`, healthcheck `wget -q -O /dev/null http://127.0.0.1:8770/healthz`, default command `serve --listen 0.0.0.0:8770 --data-dir /data`.
- `docker-compose.yml` and `.env.example`: requires `DATABAY_TOKENS` and optionally reads `DATABAY_PORT` (`8770`), `DATABAY_READ_TOKENS`, and `DATABAY_ALLOWED_ORIGINS`. `DATABAY_PUBLIC_URL` is supported by `databay serve` but not listed in `.env.example` or `docker-compose.yml`.
- `deploy/databay.service` (systemd) and `deploy/com.databay.server.plist` (launchd): service definitions running `/usr/local/bin/databay serve`.

## HTTP REST and tus 1.0.0 contract

Registered in `internal/server/server.go` and implemented in `internal/server/handlers.go` (and `internal/webui/webui.go` for the embedded Web UI). Error responses use `Content-Type: application/json; charset=utf-8` with body `{"error":"<message>"}`. HTTP `401` sets `WWW-Authenticate: Bearer realm="databay"`. Authenticated responses through `requireRole` set `X-Databay-Role: read` or `X-Databay-Role: write`.

| Method and path | Auth role | Request / query | Success status and response | Error statuses |
| --- | --- | --- | --- | --- |
| `GET /` | None | None | `200` embedded Web UI HTML shell (`Content-Security-Policy`, `X-Content-Type-Options: nosniff`) | None |
| `GET /assets/{path...}` | None | Static asset path (`styles.css`, `app.js`, `api.js`, `state.js`, `ui.js`) | `200` static CSS or ES module asset | `404` |
| `GET /healthz` | None | None | `200 {"status":"ok"}` | None |
| `HEAD /api/v1/blobs/{sha256}` | `RoleRead` | 64-char hex digest | `200` with `ETag`, `Content-Length`, `Accept-Ranges: bytes` | `400`, `404`, `500` |
| `GET /api/v1/blobs/{sha256}` | `RoleRead` | Optional `Range` header | `200` or `206` via `http.ServeContent`, `ETag`, `Cache-Control: public, max-age=31536000, immutable` | `400`, `404`, `500` |
| `/api/v1/tus`, `/api/v1/tus/` | `RoleWrite` | tus 1.0.0 `POST`/`HEAD`/`PATCH`; optional base64 `sha256` and `filename` in `Upload-Metadata` | `201`/`200`/`204`; final `PATCH` includes `X-Databay-SHA256` | `400` (`ERR_BLOB_PROMOTION`), `500` |
| `POST /api/v1/recordings/{id}/commit` | `RoleWrite` | JSON `model.CommitRequest` (non-empty `files`) | `200 model.Recording` | `400`, `422` (missing blob), `500` |
| `GET /api/v1/recordings` | `RoleRead` | Query params below | `200 {"recordings":[...]}` | `400`, `404` (missing view), `500` |
| `GET /api/v1/recordings/{id}` | `RoleRead` | Path `id` | `200 model.Recording` (includes `files`, `artifacts`, `events`) | `404`, `500` |
| `PATCH /api/v1/recordings/{id}` | `RoleWrite` | JSON `model.AnnotateRequest` | `200 model.Recording` | `400`, `404`, `500` |
| `POST /api/v1/recordings/{id}/events` | `RoleWrite` | JSON `model.AddEventRequest` | `201 model.Event` | `400`, `404`, `500` |
| `GET /api/v1/recordings/{id}/events` | `RoleRead` | Path `id` | `200 {"events":[...]}` | `404`, `500` |
| `POST /api/v1/recordings/{id}/artifacts` | `RoleWrite` | JSON `model.RegisterArtifactRequest` | `200 model.Artifact` | `400`, `404`, `422` (missing blob), `500` |
| `GET /api/v1/views` | `RoleRead` | None | `200 {"views":[...]}` | `500` |
| `PUT /api/v1/views/{name}` | `RoleWrite` | JSON `model.SavedView` (`name` taken from path) | `200 model.SavedView` | `400`, `500` |
| `GET /api/v1/stats` | `RoleRead` | None | `200 model.CatalogStats` | `500` |

### Recording query parameters (`GET /api/v1/recordings`)

- Supported parameters: `query` (FTS5), `tag` (repeatable AND), `any_tag` (repeatable OR), `source`, `device`, `quality`, `include_broken` (`1` or `true`), `has_artifact_kind`, `has_event_kind`, `min_duration_s`, `max_duration_s`, `metric` (repeatable `key<op>value` with `>=`, `<=`, `!=`, `=`, `>`, `<`), `view`, `limit` (defaults to `100`; values `<= 0` or `> 500` reset to `100`), `offset` (`< 0` resets to `0`).
- Recordings with `quality = "broken"` are excluded by default unless `quality=broken` or `include_broken=true` is set.
- `ListRecordings` returns tags, metrics, and files per recording without hydrating `artifacts` or `events`. `GetRecording` hydrates all fields.

### Validation rules (`internal/model`, `internal/blob`, `internal/store`, `internal/server`)

- Recording ID: length `1..128`, cannot contain `/` or `\`, cannot equal `.` or `..`.
- Filename in `CommitRequest` and `prepare_upload`: non-empty, cannot contain `/` or `\`.
- Digest: exactly 64 lowercase hex characters (`[0-9a-f]{64}`).
- `Quality`: `gold`, `usable` (default on commit), `noisy`, or `broken`.
- `AddEventRequest`: non-empty trimmed `kind`; when both `t_start_s` and `t_end_s` are set, `t_end_s >= t_start_s`.
- `RegisterArtifactRequest`: non-empty trimmed `kind` and `name`.
- JSON request bodies are capped at 4 MiB (`decodeJSONBody`).

## Streamable HTTP MCP contract (`/mcp`)

Implemented in `internal/server/mcp.go` using `github.com/modelcontextprotocol/go-sdk/mcp` (`Stateless: true`, `JSONResponse: true`, `DisableLocalhostProtection: true`).

- `initialize` returns `mcpInstructions` directing clients to search via `catalog_stats`/`list_recordings`/`get_recording`, upload blobs via `prepare_upload` -> `/api/v1/tus` -> `commit_recording` (or `databay push`), download via `download_urls` or `databay pull`, and never inline binary files into JSON-RPC arguments.
- Base URL for `download_urls`, `tus_endpoint`, and `commit_endpoint` resolves in this order: `Config.PublicURL` -> `X-Forwarded-Proto` + `X-Forwarded-Host` -> request TLS/`http` + `r.Host`.

| Tool | Required role | Behavior |
| --- | --- | --- |
| `list_recordings` | `RoleRead` | Queries `store.ListRecordings` and returns `{count, recordings}` |
| `get_recording` | `RoleRead` | Returns `{recording, download_urls, artifact_download_urls, pull_command}` |
| `catalog_stats` | `RoleRead` | Returns `model.CatalogStats` |
| `prepare_upload` | `RoleWrite` | Checks `blobs.Exists` per file and returns `{base_url, tus_endpoint, commit_endpoint, dedup_skipped, missing_files, steps, next_mcp_tool}` with `<DATABAY_TOKEN>` placeholder |
| `commit_recording` | `RoleWrite` | Calls `Server.commitRecording` and returns `model.Recording` |
| `annotate_recording` | `RoleWrite` | Calls `store.AnnotateRecording` and returns `model.Recording` |
| `add_event` | `RoleWrite` | Calls `store.AddEvent` and returns `model.Event` |
| `manage_views` | `RoleRead` (`""`/`"list"`) or `RoleWrite` (`"save"`) | Lists or upserts saved views |

## CLI contract (`cmd/databay`)

- Subcommands: `serve`, `push`, `pull`, `ls`, `inspect`, `annotate`, `event add`, `view ls`, `view save`, `artifact push`, `stats`, `version` (`-v`, `--version`), `help` (`-h`, `--help`).
- Flag parsing: `parseInterspersed` allows flags before or after positional arguments unless separated by `--`.
- Exit codes: `0` on success, `1` on runtime error, `2` on missing subcommand or unknown command.
- `databay pull <id>` writes transfer stats to `stderr` and prints only the materialized directory path to `stdout` when `--json` is false.
- `databay push <dir>` walks only top-level regular non-hidden files (`!IsDir()`, `!strings.HasPrefix(name, ".")`, `IsRegular()`), infers `role` (`video`, `audio`, `image`, or `file`), deduplicates via `HEAD /api/v1/blobs/{sha256}`, uploads missing blobs in 8 MiB chunks (`defaultChunkSize`) with 3 retries and `HEAD` offset recovery, and commits via `POST /api/v1/recordings/{id}/commit`.

## On-disk and SQLite persistence contract

- Data directory layout: `databay.db` (`-wal`, `-shm`), `blobs/sha256/<aa>/<bb>/<digest>`, `blobs/.tmp/`, and `staging/tus/`.
- Tables in `internal/store/sqlite.go`: `recordings`, `recording_files` (`PRIMARY KEY (recording_id, filename)`), `recording_artifacts` (`UNIQUE(recording_id, kind, name)`), `recording_tags` (`PRIMARY KEY (recording_id, tag)`), `recording_metrics` (`PRIMARY KEY (recording_id, key)`), `recording_events`, `saved_views`, and virtual `recordings_fts` (`fts5`). Child tables cascade on `recordings` delete.
- Idempotent re-commit (`Store.CommitRecording`):
  - Recomputes `fingerprint` from sorted `filename:sha256:size_bytes` entries and replaces all rows in `recording_files`.
  - Merges `facts` (`inspected.Facts` overridden by `req.Facts`; `nil` deletes a key) and `metadata` (existing overridden by `req.Metadata`; `nil` deletes a key).
  - Upserts `inspected.Metrics` then `req.Metrics` while preserving other existing metric keys.
  - Resolves `duration_s` in order: `req.DurationSec`, `inspected.DurationSec`, existing `duration_s`.
  - Preserves existing `summary`, `source`, `device`, `quality`, `tags`, `artifacts`, and `events` unless overwritten or appended by request fields.
  - Rebuilds the recording's `recordings_fts` row inside the commit transaction.

## Contract test locations

- `internal/store/sqlite_test.go`: persistence, FTS5, views, stats, and idempotent re-commit contracts.
- `internal/server/server_test.go`: bind security, auth roles, Origin guard, tus chunk resume, Range download, and all 8 MCP tools.
- `internal/client/client_test.go`: `PushDir` chunking, SHA-256 deduplication, and `Pull` read-through cache contracts.
- `cmd/databay/main_test.go`: CLI interspersed flag parsing contract.
