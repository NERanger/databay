# databay architecture

This document is the reference map for packages, runtime state ownership, and boundaries in `databay`. Human or team code ownership is not declared in this repository; ownership sections below describe runtime ownership only.

## Module map

The module `github.com/NERanger/databay` (`go 1.27.4`) contains eight Go packages.

| Package | Purpose | Non-goals | Allowed internal imports | Code and test paths |
| --- | --- | --- | --- | --- |
| `cmd/databay` | CLI entrypoint, flag and env parsing, HTTP server lifecycle | Business logic, SQL queries, blob IO | `internal/client`, `internal/model`, `internal/server` | `cmd/databay/main.go`, `cmd/databay/main_test.go` |
| `internal/model` | Shared domain structs, enums, validation helpers | Persistence, HTTP transport, formatting | None | `internal/model/types.go` (no test file) |
| `internal/blob` | Content-addressed local SHA-256 blob storage and hashing | Metadata indexing, HTTP serving, deletion or GC | None | `internal/blob/store.go` (no test file) |
| `internal/inspect` | Generic file-bundle inventory and `Inspector` registry | Built-in format-specific parsers (removed in commit `43cd773`) | None | `internal/inspect/inspector.go` (no test file) |
| `internal/webui` | Embedded zero-build HTML/CSS/ES module Web UI static bundle | Database access, auth enforcement, server routing | None | `internal/webui/webui.go`, `internal/webui/webui_test.go`, `internal/webui/static/` |
| `internal/store` | SQLite WAL catalog, FTS5 search index, views, stats | Blob storage, auth, HTTP or MCP handling | `internal/inspect`, `internal/model` | `internal/store/sqlite.go`, `internal/store/sqlite_test.go` |
| `internal/server` | HTTP router, bearer and origin auth, embedded `tusd/v2`, `/mcp` server | Direct SQL outside `store.Store`, direct blob layout outside `blob.LocalStore` | `internal/blob`, `internal/inspect`, `internal/model`, `internal/store`, `internal/webui` | `internal/server/auth.go`, `handlers.go`, `mcp.go`, `server.go`, `server_test.go` |
| `internal/client` | HTTP and tus 1.0.0 upload client plus local read-through cache | Server storage, SQLite access | `internal/blob`, `internal/model` | `internal/client/client.go`, `internal/client/client_test.go` |

### Startup, shutdown, and failure responsibilities

- `cmd/databay` (`cmdServe`) validates bind security with `server.ValidateBindSecurity`, constructs `server.Server`, serves HTTP with `ReadHeaderTimeout: 15 * time.Second`, catches `SIGINT` or `SIGTERM`, runs `httpSrv.Shutdown` with a 10-second timeout, and closes the server via `defer srv.Close()`.
- `server.New` opens `blob.NewLocalStore`, opens `store.Open`, and initializes `newTusHandler`. If `newTusHandler` fails, `server.New` closes the opened SQLite store before returning the error.
- `store.Open` opens SQLite with `db.SetMaxOpenConns(1)`, applies `WAL`, `synchronous=NORMAL`, `busy_timeout=5000`, and `foreign_keys=ON`, then runs idempotent `CREATE TABLE IF NOT EXISTS` migrations. If any pragma or migration fails, `store.Open` closes `db` before returning.

## Runtime state ownership

Every mutable state domain has one runtime owner and one mutation path.

| Field | Content-addressed blob store | Tus upload staging | SQLite catalog and FTS5 index | Local client read-through cache |
| --- | --- | --- | --- | --- |
| State domain | Immutable raw file and artifact blobs | Resumable upload chunks and tus metadata files | Recordings, files, artifacts, tags, metrics, events, saved views, FTS5 index | Materialized recording files on client disk |
| Authoritative runtime owner | `blob.LocalStore` (`internal/blob/store.go`) | Embedded `tusd/v2` handler (`internal/server/server.go`) | `store.Store` (`internal/store/sqlite.go`) | `client.Client` (`internal/client/client.go`) |
| Canonical representation | Files at `<data-dir>/blobs/sha256/<aa>/<bb>/<digest>` | `filestore` `.bin` and `.info` files plus `filelocker` locks under `<data-dir>/staging/tus/` | SQLite database `<data-dir>/databay.db` (with `-wal` and `-shm`) | Files under `$DATABAY_CACHE_DIR/recordings/<id>/` or `--out` dir |
| Mutation authority | `PutReader` and `PutFromFile`, invoked only by `PreFinishResponseCallback` | `/api/v1/tus` and `/api/v1/tus/` routes (`POST`, `HEAD`, `PATCH`) | `CommitRecording`, `AnnotateRecording`, `AddEvent`, `UpsertArtifact`, `SaveView` | `Client.Pull` calling `materializeBlob` |
| Readers and projections | `Exists`, `Stat`, `Open`, `Path` via `/api/v1/blobs/{sha256}`, `prepare_upload`, and `commitRecording` | `tusd/v2` `HEAD` offset checks | `GetRecording`, `ListRecordings`, `ListEvents`, `GetView`, `ListViews`, `Stats`, plus derived `recordings_fts` | Downstream local tools reading the directory printed by `databay pull` |
| State categories | Persisted immutable content | In-flight upload operation state | Persisted catalog state (`recordings*`, `saved_views`) vs derived projection (`recordings_fts`) | Non-authoritative local cache derived from server blobs |
| Concurrency ownership | Temp files via `os.CreateTemp(s.tmpDir, "blob-*")`; `os.Stat` check before `os.Rename` skips duplicate writes | `filelocker.New(uploadDir)` per upload ID | Single connection pool `db.SetMaxOpenConns(1)`, `PRAGMA busy_timeout=5000`, `BEGIN`/`COMMIT` transactions | Temp files via `os.CreateTemp(filepath.Dir(dstPath), ".pull-*")` and atomic `os.Rename` |
| Lifecycle ownership | `blob.NewLocalStore` creates dirs; no delete or garbage-collection path exists | `server.newTusHandler` creates dir; `PreFinishResponseCallback` deletes `.bin` and `.info` after promotion | `store.Open` initializes and migrates; `Store.Close` closes DB on shutdown | `Client.Pull` creates `destDir` and temp files; no cache eviction exists |
| Persistence boundary | Durable on disk after `tmp.Sync()` and `os.Rename` | Ephemeral across upload session; promoted to `blob.LocalStore` on completion | Durable in SQLite WAL | Re-fetchable from server blobs if missing or digest-mismatched |
| Recovery and reconciliation | Interrupted writes leave temp files removed on `defer`; partial writes never enter `blobs/sha256/` | Clients resume via `HEAD` `Upload-Offset`; abandoned incomplete uploads have no background sweeper | Uncommitted transactions roll back; `CommitRecording` idempotently replaces `recording_files` and preserves annotations, tags, artifacts, and events | `materializeBlob` hashes any existing target file and re-downloads if SHA-256 differs or file is missing |
| Uncertainty semantics | `Stat`/`Open` return `blob.ErrNotFound` or `blob.ErrInvalidDigest`; never guessed | Missing upload ID returns tus 404 | `GetRecording`/`AnnotateRecording`/`AddEvent`/`GetView` return `store.ErrNotFound` when absent; `ListRecordings` excludes `broken` unless requested | Digest mismatch fails `Pull` with error before `os.Rename` |
| Events and observability | Promoted digest returned in `X-Databay-SHA256` response header | `tusd` logs upload lifecycle to `slog` or stdout | SQLite rows carry `created_at` and `updated_at` UTC RFC3339 timestamps; `recording_events` records `author` | `databay pull` logs downloaded vs cached file counts to `stderr` |
| Test ownership | Indirectly tested by `internal/server/server_test.go` and `internal/client/client_test.go` | `TestTusResumableUploadCommitRangeDownloadAndMCP` and `TestPushDedupAndPullReadThroughCache` | `TestCommitAnnotateEventsArtifactsViewsAndQueries` | `TestPushDedupAndPullReadThroughCache` |
| Forbidden writers | Handlers, MCP tools, `store.Store`, CLI | Handlers, `blob.LocalStore`, `store.Store` | HTTP handlers, MCP tools, `blob.LocalStore`, CLI | Any server component |

## Architectural boundaries

### External HTTP and auth boundary

- Location: `internal/server/auth.go`, `internal/server/server.go`, `internal/server/handlers.go`.
- Security guard: `ValidateBindSecurity` refuses non-loopback binds without `ReadTokens`, `WriteTokens`, or `AllowInsecureNoAuth`.
- Authentication and authorization: `requireRole` parses `Authorization: Bearer <token>` and compares with `subtle.ConstantTimeCompare`. When zero tokens are configured, loopback requests (`AllowInsecureNoAuth || isLoopbackRemote`) receive `RoleWrite` and non-loopback requests receive `RoleNone`. Authenticated responses include `X-Databay-Role: read|write`.
- Validation and error mapping: `decodeJSONBody` limits JSON bodies to 4 MiB (`4<<20`). `mapStoreError` and `statusForStoreError` translate `store.ErrNotFound` / `blob.ErrNotFound` to HTTP 404, `store.ErrInvalid` / `blob.ErrInvalidDigest` / `blob.ErrDigestMismatch` to HTTP 400, missing blobs on commit or artifact registration to HTTP 422, and unexpected errors to HTTP 500.
- Public health and static UI exceptions: `GET /healthz` bypasses auth and returns `200 {"status":"ok"}`. `GET /` (`GET /{$}`) and `GET /assets/` serve the embedded static Web UI shell without vault data and rely on `/api/v1/*` bearer enforcement for all catalog and blob access.
- Proven by: `TestAuthAndOriginGuards` and `TestWebUIRoutesAndRoleHeader` in `internal/server/server_test.go`.

### Tus upload to immutable blob boundary

- Location: `internal/server/server.go` (`newTusHandler`) to `internal/blob/store.go` (`LocalStore.PutFromFile`).
- Control and data flow: `tusd/v2` handles `POST`, `HEAD`, and `PATCH` under `/api/v1/tus` behind `requireRole(RoleWrite)`. On upload completion, `PreFinishResponseCallback` passes the staged binary path and optional base64-decoded `sha256` metadata to `s.blobs.PutFromFile`, then deletes both the staged `.bin` and `.info` files regardless of outcome.
- Error translation: `blob.ErrInvalidDigest` and `blob.ErrDigestMismatch` map to HTTP 400 `ERR_BLOB_PROMOTION`; other errors map to HTTP 500.
- Proven by: `TestTusResumableUploadCommitRangeDownloadAndMCP` in `internal/server/server_test.go`.

### MCP protocol boundary

- Location: `internal/server/mcp.go` and `internal/server/server.go`.
- Middleware stack: `requireOrigin` (blocks disallowed `Origin` headers; defaults to `localhost`, `127.0.0.1`, `::1` over `http`/`https`) -> `requireRole(RoleRead)` -> `withBaseURL` -> `mcp.NewStreamableHTTPHandler` (`Stateless: true`, `JSONResponse: true`, `DisableLocalhostProtection: true`).
- Write enforcement inside handlers: mutating tools (`prepare_upload`, `commit_recording`, `annotate_recording`, `add_event`, and `manage_views` when `action="save"`) call `requireWriteCtx(ctx)` to enforce `RoleWrite`.
- Shared write path: MCP `commit_recording` calls `Server.commitRecording`, sharing file validation, blob existence and size verification, and `inspector.InspectBundle` with REST `POST /api/v1/recordings/{id}/commit`.
- Token secrecy: `prepare_upload` returns `"Authorization": "Bearer <DATABAY_TOKEN>"` placeholder text and never echoes configured server tokens.
- Proven by: `TestAuthAndOriginGuards` and `TestTusResumableUploadCommitRangeDownloadAndMCP` in `internal/server/server_test.go`.

### CLI and client boundary

- Location: `cmd/databay/main.go` to `internal/client/client.go`.
- Responsibilities: `cmd/databay` parses flags (`parseInterspersed`) and env fallbacks, formats stdout/stderr, and sets exit codes (`0` success, `1` error, `2` usage/unknown command). `client.Client` owns directory walking (`PushDir` reads top-level non-hidden regular files only), SHA-256 deduplication checks, 8 MiB chunked tus uploads with 3 retries and `HEAD` offset recovery, REST calls, and SHA-256 verified local cache materialization (`Pull`).
- Proven by: `TestParseInterspersed` in `cmd/databay/main_test.go` and `TestPushDedupAndPullReadThroughCache` in `internal/client/client_test.go`.
