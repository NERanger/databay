---
name: verify-databay
description: Use ONLY when verifying live runtime behavior of the databay server, CLI, tus uploads, local cache, or /mcp endpoint against a compiled binary. Builds and starts an isolated databay instance, drives real CLI and HTTP/MCP paths, captures proof artifacts, and cleans up only its own process. Do not use when running unit-only checks, static refactors, or pure documentation edits.
metadata:
  audience: software-engineering
  workflow: runtime-verification
---

# Verify databay runtime

Build the `databay` binary, launch an isolated server in a temporary directory, drive CLI, HTTP, tus, cache, and MCP paths, capture proof files, and stop only the launched server.

## Use When

- Verifying changes to `cmd/databay`, `internal/server`, `internal/client`, `internal/store`, `internal/blob`, or `internal/inspect` against a real process.
- Checking end-to-end tus uploads, deduplication, `databay pull` caching, or `/mcp` responses.

## Do Not Use When

- Running unit-only checks or static refactors where `go test -race ./...` and `go vet ./...` suffice.
- Editing only documentation files.

## Read First

- [contracts.md](../../../docs/contracts.md)
- [testing.md](../../../docs/testing.md)

## Preconditions

- `go` toolchain (`go 1.27+`), `curl`, and `python3` available in `PATH`.
- Loopback networking (`127.0.0.1`) permitted.
- Run from the repository root.

## Launch

Create isolated temporary directories, build a static binary outside `./bin`, pick a free loopback port, and start `databay serve`.

```sh
RUN_DIR=$(mktemp -d)
DATA_DIR="$RUN_DIR/data"
CACHE_DIR="$RUN_DIR/cache"
EVIDENCE_DIR="$RUN_DIR/evidence"
BIN="$RUN_DIR/databay"
mkdir -p "$DATA_DIR" "$CACHE_DIR" "$EVIDENCE_DIR"

WRITE_TOK="verify-write-tok"
READ_TOK="verify-read-tok"
PORT=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')
BASE_URL="http://127.0.0.1:$PORT"

CGO_ENABLED=0 go build -o "$BIN" ./cmd/databay
"$BIN" serve --listen "127.0.0.1:$PORT" --data-dir "$DATA_DIR" --token "$WRITE_TOK" --read-token "$READ_TOK" >"$EVIDENCE_DIR/server.log" 2>&1 &
SERVER_PID=$!
```

Wait until both `/healthz` and authenticated `/api/v1/stats` succeed. That confirms HTTP routing, bearer authentication, and the SQLite catalog are ready.

```sh
for _ in $(seq 1 40); do
	if curl -fsS "$BASE_URL/healthz" >/dev/null 2>&1 && \
		curl -fsS -H "Authorization: Bearer $READ_TOK" "$BASE_URL/api/v1/stats" >/dev/null 2>&1; then
		break
	fi
	sleep 0.1
done
```

## Doctor

Run read-only checks to confirm process ownership, binary version, health endpoint, and auth enforcement.

```sh
{
	kill -0 "$SERVER_PID" && echo "pid_alive=$SERVER_PID"
	"$BIN" version
	echo "healthz=$(curl -sS "$BASE_URL/healthz")"
	echo "webui_index_code=$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/")"
	echo "webui_asset_code=$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/assets/app.js")"
	echo "stats_no_auth_code=$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/api/v1/stats")"
	echo "stats_auth=$(curl -fsS -H "Authorization: Bearer $READ_TOK" "$BASE_URL/api/v1/stats")"
} >"$EVIDENCE_DIR/doctor.txt"
```

Verify `doctor.txt` shows `pid_alive`, `"status":"ok"`, `webui_index_code=200`, `webui_asset_code=200`, `stats_no_auth_code=401`, and `total_recordings:0`.

## Drive

Create a sample directory with two regular files and one hidden `.ignore` file, then drive the user workflows.

```sh
SAMPLE_DIR="$RUN_DIR/sample_rec"
mkdir -p "$SAMPLE_DIR"
printf 'sensor stream bytes\n' >"$SAMPLE_DIR/sensor.bin"
printf 'fake video bytes\n' >"$SAMPLE_DIR/clip.mp4"
printf 'ignored hidden file\n' >"$SAMPLE_DIR/.ignore"

"$BIN" push "$SAMPLE_DIR" --url "$BASE_URL" --token "$WRITE_TOK" --id verify_rec --source smoke --device local_rig --duration 12.5 --tag verify --json >"$EVIDENCE_DIR/push1.json"
"$BIN" push "$SAMPLE_DIR" --url "$BASE_URL" --token "$WRITE_TOK" --id verify_rec --json >"$EVIDENCE_DIR/push2.json"

"$BIN" ls --url "$BASE_URL" --token "$READ_TOK" --tag verify --json >"$EVIDENCE_DIR/ls.json"
"$BIN" annotate verify_rec --url "$BASE_URL" --token "$WRITE_TOK" --summary "Verified runtime run" --add-tag checked --json >"$EVIDENCE_DIR/annotate.json"
"$BIN" event add verify_rec --url "$BASE_URL" --token "$WRITE_TOK" --kind smoke --start 1.0 --end 2.5 --summary "Smoke event" >"$EVIDENCE_DIR/event.json"
"$BIN" inspect verify_rec --url "$BASE_URL" --token "$READ_TOK" --json >"$EVIDENCE_DIR/inspect.json"
"$BIN" stats --url "$BASE_URL" --token "$READ_TOK" >"$EVIDENCE_DIR/stats.json"

"$BIN" pull verify_rec --url "$BASE_URL" --token "$READ_TOK" --cache-dir "$CACHE_DIR" --json >"$EVIDENCE_DIR/pull1.json"
"$BIN" pull verify_rec --url "$BASE_URL" --token "$READ_TOK" --cache-dir "$CACHE_DIR" --json >"$EVIDENCE_DIR/pull2.json"
"$BIN" pull verify_rec --url "$BASE_URL" --token "$READ_TOK" --cache-dir "$CACHE_DIR" >"$EVIDENCE_DIR/pull_path.txt" 2>"$EVIDENCE_DIR/pull_path.err"

curl -fsS -X POST "$BASE_URL/mcp" \
	-H "Authorization: Bearer $READ_TOK" \
	-H "Content-Type: application/json" \
	-H "Accept: application/json, text/event-stream" \
	-d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"verify-databay","version":"1.0"}}}' \
	>"$EVIDENCE_DIR/mcp_init.json"

curl -fsS -X POST "$BASE_URL/mcp" \
	-H "Authorization: Bearer $READ_TOK" \
	-H "Content-Type: application/json" \
	-H "Accept: application/json, text/event-stream" \
	-d '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}' \
	>"$EVIDENCE_DIR/mcp_tools.json"

curl -s -o /dev/null -w '%{http_code}\n' -X POST "$BASE_URL/mcp" \
	-H "Authorization: Bearer $READ_TOK" \
	-H "Origin: https://evil.example" \
	-H "Content-Type: application/json" \
	-d '{}' >"$EVIDENCE_DIR/mcp_bad_origin.status"
```

## Evidence

Inspect all saved outputs in `$EVIDENCE_DIR` before removing `$RUN_DIR`.

- `push1.json`: `uploaded_files` is `2`, `skipped_files` is `0`.
- `push2.json`: `uploaded_files` is `0`, `skipped_files` is `2`, `bytes_uploaded` is `0`.
- `inspect.json`: `summary` is `"Verified runtime run"`, `tags` contains `"verify"` and `"checked"`, `events` has `1` entry, `files` has `2` entries (`.ignore` excluded).
- `pull1.json`: `downloaded_files` is `2`, `cached_files` is `0`.
- `pull2.json`: `downloaded_files` is `0`, `cached_files` is `2`, `bytes_downloaded` is `0`.
- `pull_path.txt`: prints `$CACHE_DIR/recordings/verify_rec` with both materialized files present.
- `mcp_init.json`: includes `"instructions"` mentioning `prepare_upload`.
- `mcp_tools.json`: lists all 8 MCP tools.
- `mcp_bad_origin.status`: `403`.
- `server.log`: clean shutdown with no panics.

## Cleanup

Stop only `$SERVER_PID` and confirm proof files remain readable before deleting `$RUN_DIR`.

```sh
kill "$SERVER_PID"
wait "$SERVER_PID" 2>/dev/null || true
ls -1 "$EVIDENCE_DIR"
```

Once you have verified the evidence outputs, remove `$RUN_DIR` (`rm -rf "$RUN_DIR"`).

## Stop And Ask

- Stop if verification would write into an existing non-temporary data directory or cache directory.
- Stop if verification requires binding a non-loopback address, using production tokens, or invoking Docker, `systemd`, or `launchd`.
