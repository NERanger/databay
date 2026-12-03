# databay

`databay` is a single-binary Go data vault and Streamable HTTP MCP catalog for multi-file recordings. It stores immutable content-addressed blobs on disk, indexes metadata and time-bounded events in SQLite WAL with FTS5, accepts resumable uploads via tus 1.0.0, and materializes recordings locally through a read-through cache.

## Quickstart

Build the static binary and start a local server:

```sh
CGO_ENABLED=0 go build -o ./bin/databay ./cmd/databay
./bin/databay serve --listen 127.0.0.1:8770 --data-dir ./data --token dev-write-token
```

In a second terminal, push a directory, inspect it, and pull it through the cache:

```sh
export DATABAY_URL=http://127.0.0.1:8770
export DATABAY_TOKEN=dev-write-token

./bin/databay push /path/to/recording_dir --source field --device camera_rig --duration 42.5 --facts-file facts.json --tag outdoor
./bin/databay ls --tag outdoor
./bin/databay inspect recording_dir
SESSION_DIR=$(./bin/databay pull recording_dir)
```

## CLI reference

| Command | Purpose |
| --- | --- |
| `databay serve` | Run the HTTP API, tus upload endpoint, and `/mcp` server |
| `databay push <dir>` | Hash files, deduplicate blobs, upload missing files via tus, and commit a recording (supports `--duration` and `--facts-file`) |
| `databay pull <id>` | Materialize files into `$DATABAY_CACHE_DIR/recordings/<id>` and print the directory path |
| `databay ls` | Query recordings by FTS text, tags, source, device, quality, metrics, or saved view |
| `databay inspect <id>` | Print full recording JSON including files, facts, metrics, artifacts, and events |
| `databay annotate <id>` | Update summary, quality, tags, or numeric metrics |
| `databay event add <id>` | Attach a point or time-bounded event to a recording |
| `databay view ls` | List saved query views |
| `databay view save <name>` | Save a named query filter |
| `databay artifact push <id>` | Upload a derived file and attach it to a recording |
| `databay stats` | Print catalog totals, distributions, and unannotated recording IDs |

## HTTP API, Web UI, and MCP

`databay serve` mounts four interfaces on one port:

1. Embedded Web UI at `GET /` (with static assets under `/assets/`) for browsing, FTS5 search, faceted filtering, inspecting files/events/facts, managing saved views, and inline annotations.
2. Resumable uploads at `/api/v1/tus` (`POST`, `HEAD`, `PATCH`) backed by `tusd/v2`. Supply base64 `sha256` upload metadata to enforce digest verification before blob promotion.
3. REST API under `/api/v1/` for blob checks (`HEAD /api/v1/blobs/{sha256}`), `Range` downloads (`GET /api/v1/blobs/{sha256}`), atomic two-phase commits (`POST /api/v1/recordings/{id}/commit`), search, annotations, events, artifacts, saved views, and stats.
4. Streamable HTTP MCP at `/mcp` exposing `list_recordings`, `get_recording`, `catalog_stats`, `prepare_upload`, `commit_recording`, `annotate_recording`, `add_event`, and `manage_views`.

Non-loopback binds refuse to start without `--token` or `--read-token` unless `--allow-insecure-no-auth` is set. Requests to `/mcp` that include an `Origin` header are checked against `--allowed-origin`, which defaults to `localhost` and `127.0.0.1`. Pass `--public-url` (or `DATABAY_PUBLIC_URL`) behind a reverse proxy so `/mcp` advertises external download and tus upload URLs.

Connect any Streamable HTTP MCP client to `http://<host>:8770/mcp` with header `Authorization: Bearer <token>`.

## Deployment

### Docker Compose

1. Copy `.env.example` to `.env` and set `DATABAY_TOKENS`.
2. Start the container:

```sh
docker compose up -d --build
```

The container mounts `/data` as a persistent volume and exposes port `8770`.

### systemd or launchd

- Linux systemd unit: [databay.service](deploy/databay.service)
- macOS launchd plist: [com.databay.server.plist](deploy/com.databay.server.plist)

## Architecture notes

`databay` is format-agnostic. The server records generic file inventories (`file_count`, `total_bytes`, `filenames`, `extensions`) on commit and accepts arbitrary domain `duration_s`, `facts`, `metrics`, `events`, and derived `artifacts` from any upstream ingestion pipeline.
